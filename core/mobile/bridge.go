package mobile

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/EndlessAstro/QUICTT/core"
	"github.com/EndlessAstro/QUICTT/core/protocol"
	"github.com/EndlessAstro/QUICTT/core/transport"
	"github.com/EndlessAstro/QUICTT/core/turnvk"
)

const version = "0.4.1"

// SocketProtector marks outbound socket file descriptors so Android VpnService
// excludes them from the active VPN tunnel route.
type SocketProtector interface {
	Protect(fd int32) bool
}

// TurnProvider supplies TURN relay credentials (either JSON or newline/comma-separated turn:// URIs).
type TurnProvider interface {
	FetchCredentials() (string, error)
}

// EventListener receives engine lifecycle transitions and diagnostic log lines.
type EventListener interface {
	OnStateChanged(state string)
	OnLog(line string)
}

// PacketSink receives decrypted downlink IPv4/IPv6 packets when using callback mode instead of AttachTun.
type PacketSink interface {
	WritePacket(packet []byte) error
}

// CoreVersion returns the semantic version of the embedded QUICTT Go core.
func CoreVersion() string {
	return version
}

// ParseProfile validates a quictt:// URI and returns formatted JSON metadata for UI display.
func ParseProfile(uri string) (string, error) {
	p, err := protocol.DecodeURI(uri)
	if err != nil {
		return "", err
	}
	out, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

type authSummaryJSON struct {
	AssignedIP    string   `json:"assigned_ip"`
	SubnetMask    string   `json:"subnet_mask"`
	PrefixLen     int      `json:"prefix_len"`
	DNSServers    []string `json:"dns_servers"`
	MTU           int      `json:"mtu"`
	ServerVersion string   `json:"server_version"`
	KeepaliveSec  int      `json:"keepalive_sec"`
}

type jsonTurnCreds struct {
	URLs     []string `json:"urls"`
	Username string   `json:"username"`
	Password string   `json:"password"`
	TTLSec   int      `json:"ttl_sec"`
}

type turnProviderAdapter struct {
	provider TurnProvider

	mu    sync.Mutex
	vk    *turnvk.Provider
	vkKey string
}

type vkSpec struct {
	CallLink    string   `json:"vk_call_link"`
	CallLinks   []string `json:"vk_call_links"`
	AccessToken string   `json:"vk_access_token"`
}

// hasCallLinks reports whether a profile still carries VK call links/hashes.
// VK disabled anonymous joins, so such a spec must be rejected with a clear
// message instead of silently falling back.
func (s vkSpec) hasCallLinks() bool {
	if strings.TrimSpace(s.CallLink) != "" {
		return true
	}
	for _, link := range s.CallLinks {
		if strings.TrimSpace(link) != "" {
			return true
		}
	}
	return false
}

func (s vkSpec) cacheKey() string {
	return s.AccessToken
}

func (s vkSpec) isEmpty() bool {
	return strings.TrimSpace(s.AccessToken) == ""
}

// vkProviderFor returns a cached VK provider when raw is a VK spec JSON object
// ({"vk_access_token":...}). Call-link specs are rejected: VK no longer allows
// anonymous joins, so only VK Teams (empty spec) and token mode work.
func (a *turnProviderAdapter) vkProviderFor(raw string) (*turnvk.Provider, bool, error) {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") {
		return nil, false, nil
	}
	var spec vkSpec
	if err := json.Unmarshal([]byte(trimmed), &spec); err != nil {
		return nil, false, nil
	}
	spec.CallLink = strings.TrimSpace(spec.CallLink)
	spec.AccessToken = strings.TrimSpace(spec.AccessToken)
	if spec.hasCallLinks() {
		return nil, true, turnvk.ErrAnonymousCallsRemoved
	}
	if spec.isEmpty() {
		return nil, false, nil
	}
	key := spec.cacheKey()

	a.mu.Lock()
	defer a.mu.Unlock()
	if a.vk != nil && a.vkKey == key {
		return a.vk, true, nil
	}
	provider, err := turnvk.New(turnvk.Config{
		AccessToken: spec.AccessToken,
	})
	if err != nil {
		return nil, true, err
	}
	a.vk = provider
	a.vkKey = key
	return provider, true, nil
}

func (a *turnProviderAdapter) GetCredentials(ctx context.Context) (transport.TurnCredentials, error) {
	return a.GetCredentialsForStream(ctx, 1)
}

func (a *turnProviderAdapter) GetCredentialsForStream(ctx context.Context, streamID int) (transport.TurnCredentials, error) {
	if a.provider == nil {
		return transport.TurnCredentials{}, errors.New("mobile: TURN provider is not configured")
	}
	raw, err := a.provider.FetchCredentials()
	if err != nil {
		return transport.TurnCredentials{}, err
	}
	if vk, ok, err := a.vkProviderFor(raw); ok {
		if err != nil {
			return transport.TurnCredentials{}, err
		}
		return vk.GetCredentialsForStream(ctx, streamID)
	}
	return parseTurnCredentialsString(raw)
}

func normalizeTurnAddress(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.IndexByte(s, '?'); idx >= 0 {
		s = s[:idx]
	}
	lu := strings.ToLower(s)
	if strings.HasPrefix(lu, "turns://") {
		s = s[len("turns://"):]
	} else if strings.HasPrefix(lu, "turn://") {
		s = s[len("turn://"):]
	} else if strings.HasPrefix(lu, "turns:") {
		s = s[len("turns:"):]
	} else if strings.HasPrefix(lu, "turn:") {
		s = s[len("turn:"):]
	}
	if at := strings.LastIndexByte(s, '@'); at >= 0 {
		s = s[at+1:]
	}
	return strings.TrimSpace(s)
}

func parseTurnCredentialsString(raw string) (transport.TurnCredentials, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return transport.TurnCredentials{}, errors.New("mobile: TURN credentials are empty")
	}
	if strings.HasPrefix(trimmed, "{") {
		var jc jsonTurnCreds
		if err := json.Unmarshal([]byte(trimmed), &jc); err != nil {
			return transport.TurnCredentials{}, fmt.Errorf("parse TURN JSON credentials: %w", err)
		}
		if len(jc.URLs) == 0 {
			return transport.TurnCredentials{}, errors.New("mobile: TURN credentials JSON contains no urls")
		}
		for i, u := range jc.URLs {
			jc.URLs[i] = normalizeTurnAddress(u)
		}
		creds := transport.TurnCredentials{
			URLs:     jc.URLs,
			Username: jc.Username,
			Password: jc.Password,
		}
		if jc.TTLSec > 0 {
			creds.ExpiresAt = time.Now().Add(time.Duration(jc.TTLSec) * time.Second)
		}
		return creds, nil
	}

	fields := strings.FieldsFunc(trimmed, func(r rune) bool {
		return r == '\n' || r == '\r' || r == ',' || r == ';'
	})
	var uris []string
	for _, f := range fields {
		if s := strings.TrimSpace(f); s != "" {
			uris = append(uris, s)
		}
	}
	stp, err := transport.NewStandardTurnProvider(uris)
	if err != nil {
		return transport.TurnCredentials{}, err
	}
	return stp.GetCredentials(context.Background())
}

// Controller wraps core.ClientEngine behind gomobile-safe primitive types.
type Controller struct {
	listener     EventListener
	protector    SocketProtector
	turnProvider TurnProvider

	mu                  sync.Mutex
	turnTransport       string
	rtpPayloadType      uint8
	srtpMode            string
	turnStreamsOverride int
	bootstrapDNS        string
	engine              *core.ClientEngine
	engineCancel        context.CancelFunc
	tunFile             io.ReadWriteCloser
	sink                PacketSink
	tunDone             chan struct{}

	loggedFirstUplink   atomic.Bool
	loggedFirstDownlink atomic.Bool
	lastUplinkErrSec    atomic.Int64
	lastDownlinkErrSec  atomic.Int64
}

// SetBootstrapDNS sets an optional pre-connect DNS server (e.g. "77.88.8.8") used to resolve
// the QUICTT server host and TURN relays before the VPN tunnel comes up.
func (c *Controller) SetBootstrapDNS(dns string) {
	c.mu.Lock()
	c.bootstrapDNS = strings.TrimSpace(dns)
	c.mu.Unlock()
}

func (c *Controller) emitLog(line string) {
	if c.listener != nil {
		c.listener.OnLog(line)
	}
}

func shouldLogRateLimited(lastUnixSec *atomic.Int64) bool {
	now := time.Now().Unix()
	prev := lastUnixSec.Load()
	if now-prev < 5 {
		return false
	}
	return lastUnixSec.CompareAndSwap(prev, now)
}

// ConfigureRuntime applies mobile-specific TURN transport ("udp"/"tcp"), RTP payload type (111/96),
// and stream pool count (1..12) before Connect is called.
func (c *Controller) ConfigureRuntime(turnTransport string, rtpPayloadType int32, turnStreams int32) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := strings.ToLower(strings.TrimSpace(turnTransport))
	if t != "tcp" {
		t = "udp"
	}
	c.turnTransport = t
	if rtpPayloadType > 0 && rtpPayloadType <= 127 {
		c.rtpPayloadType = uint8(rtpPayloadType)
	}
	if turnStreams >= 1 && turnStreams <= protocol.MaxTurnStreams {
		c.turnStreamsOverride = int(turnStreams)
	}
}

// SetSRTPMode selects the TURN media masking profile: "unified" (default),
// "audio" or "video". Ignored for direct mode.
func (c *Controller) SetSRTPMode(mode string) {
	c.mu.Lock()
	c.srtpMode = strings.ToLower(strings.TrimSpace(mode))
	c.mu.Unlock()
}

// NewController constructs a mobile Controller bound to Android callbacks.
func NewController(listener EventListener, protector SocketProtector, turnProvider TurnProvider) *Controller {
	return &Controller{
		listener:     listener,
		protector:    protector,
		turnProvider: turnProvider,
	}
}

// Connect parses uri, starts ClientEngine with optional modeOverride ("", "direct", "turn", "auto"),
// and returns the server-assigned interface configuration serialized as JSON.
func (c *Controller) Connect(uri string, modeOverride string) (string, error) {
	return c.connectWithDialer(uri, modeOverride, "android-quictt", nil)
}

func (c *Controller) connectWithDialer(uri string, modeOverride string, deviceID string, dialFn core.StreamDialFunc) (string, error) {
	prof, err := protocol.DecodeURI(uri)
	if err != nil {
		return "", err
	}
	if m := strings.TrimSpace(modeOverride); m != "" {
		prof.Mode = m
	}

	c.Stop()

	var protectorFn transport.SocketProtector
	if c.protector != nil {
		protectorFn = func(fd int) bool {
			return c.protector.Protect(int32(fd))
		}
	}

	var turnAdapter transport.TurnCredentialsProvider
	if c.turnProvider != nil {
		turnAdapter = &turnProviderAdapter{provider: c.turnProvider}
	}

	c.mu.Lock()
	turnProto := c.turnTransport
	rtpPT := c.rtpPayloadType
	srtpMode := c.srtpMode
	streamsOverride := c.turnStreamsOverride
	bootstrapDNS := c.bootstrapDNS
	c.mu.Unlock()
	c.loggedFirstUplink.Store(false)
	c.loggedFirstDownlink.Store(false)

	if streamsOverride >= 1 && streamsOverride <= protocol.MaxTurnStreams {
		prof.TurnStreams = streamsOverride
	}

	eng, err := core.NewClientEngine(core.EngineConfig{
		Profile:        prof,
		DeviceID:       deviceID,
		TurnProvider:   turnAdapter,
		TurnTransport:  turnProto,
		RTPPayloadType: rtpPT,
		SRTPMode:       srtpMode,
		ProtectSocket:  protectorFn,
		BootstrapDNS:   bootstrapDNS,
		Autopilot:      transport.DefaultAutopilotConfig(),
		DialStreamFn:   dialFn,
		OnDownlink:     c.handleDownlink,
		OnStateChange: func(st core.EngineState) {
			if c.listener != nil {
				c.listener.OnStateChanged(string(st))
			}
		},
		OnLog: func(line string) {
			if c.listener != nil {
				c.listener.OnLog(line)
			}
		},
	})
	if err != nil {
		return "", err
	}

	engineCtx, engineCancel := context.WithCancel(context.Background())

	c.mu.Lock()
	c.engine = eng
	c.engineCancel = engineCancel
	c.mu.Unlock()

	connectTimer := time.AfterFunc(45*time.Second, engineCancel)
	err = eng.Start(engineCtx)
	connectTimer.Stop()
	if err != nil {
		engineCancel()
		_ = eng.Stop()
		c.mu.Lock()
		if c.engine == eng {
			c.engine = nil
			c.engineCancel = nil
		}
		c.mu.Unlock()
		return "", err
	}

	cfg := eng.AssignedConfig()
	prefix := 24
	if mask := net.ParseIP(cfg.SubnetMask).To4(); mask != nil {
		ones, _ := net.IPMask(mask).Size()
		if ones > 0 {
			prefix = ones
		}
	}
	summary := authSummaryJSON{
		AssignedIP:    cfg.AssignedIP,
		SubnetMask:    cfg.SubnetMask,
		PrefixLen:     prefix,
		DNSServers:    cfg.DNSServers,
		MTU:           cfg.MTU,
		ServerVersion: cfg.ServerVersion,
		KeepaliveSec:  cfg.KeepaliveSec,
	}
	raw, err := json.Marshal(summary)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func (c *Controller) handleDownlink(pkt []byte) {
	if len(pkt) == 0 {
		return
	}
	c.mu.Lock()
	tunF := c.tunFile
	sink := c.sink
	c.mu.Unlock()

	if tunF != nil {
		if _, err := tunF.Write(pkt); err != nil {
			if shouldLogRateLimited(&c.lastDownlinkErrSec) {
				c.emitLog(fmt.Sprintf("[TUN] downlink write err (len=%d): %v", len(pkt), err))
			}
		} else if c.loggedFirstDownlink.CompareAndSwap(false, true) {
			c.emitLog(fmt.Sprintf("[TUN] first downlink pkt len=%d", len(pkt)))
		}
	} else if sink != nil {
		if err := sink.WritePacket(pkt); err == nil && c.loggedFirstDownlink.CompareAndSwap(false, true) {
			c.emitLog(fmt.Sprintf("[TUN] first downlink pkt len=%d", len(pkt)))
		}
	}
}

// AttachTun duplicates the Android VpnService TUN file descriptor and pumps packets
// in Go background goroutines until Stop is called.
func (c *Controller) AttachTun(fd int32, mtu int32) error {
	tunF, err := openDupTun(int(fd))
	if err != nil {
		return err
	}

	c.mu.Lock()
	if c.engine == nil {
		c.mu.Unlock()
		_ = tunF.Close()
		return errors.New("mobile: engine is not connected")
	}
	if c.tunFile != nil {
		_ = c.tunFile.Close()
	}
	c.tunFile = tunF
	eng := c.engine
	doneCh := make(chan struct{})
	c.tunDone = doneCh
	c.mu.Unlock()

	bufSize := int(mtu) + 64
	if bufSize < 2048 {
		bufSize = 2048
	}
	// Decouple the TUN read from the QUIC send. quic-go's datagram queue is
	// short (32 datagrams) and Add blocks when it is full, so sending inline
	// from the TUN loop throttles the tunnel to one datagram per send call and
	// drops bursts. A small bounded queue plus a dedicated sender keeps the TUN
	// read loop free while still applying backpressure when the link is really
	// saturated.
	uplinkCh := make(chan []byte, 512)
	go func() {
		for pkt := range uplinkCh {
			if err := eng.SendUplink(pkt); err != nil {
				if shouldLogRateLimited(&c.lastUplinkErrSec) {
					c.emitLog(fmt.Sprintf("[TUN] uplink send err (len=%d): %v", len(pkt), err))
				}
			} else if c.loggedFirstUplink.CompareAndSwap(false, true) {
				c.emitLog(fmt.Sprintf("[TUN] first uplink pkt len=%d", len(pkt)))
			}
		}
	}()
	go func() {
		defer close(doneCh)
		defer close(uplinkCh)
		buf := make([]byte, bufSize)
		for {
			n, err := tunF.Read(buf)
			if err != nil {
				return
			}
			if n < 20 {
				continue
			}
			ver := buf[0] >> 4
			if ver != 4 && ver != 6 {
				continue
			}
			pkt := make([]byte, n)
			copy(pkt, buf[:n])
			select {
			case uplinkCh <- pkt:
			case <-doneCh:
				return
			}
		}
	}()
	return nil
}

// AttachPacketSink registers a Kotlin/Java downlink receiver when AttachTun is not used.
func (c *Controller) AttachPacketSink(sink PacketSink) {
	c.mu.Lock()
	c.sink = sink
	c.mu.Unlock()
}

// PushOutboundPacket sends a single raw IPv4/IPv6 packet into the active ClientEngine.
func (c *Controller) PushOutboundPacket(packet []byte) error {
	c.mu.Lock()
	eng := c.engine
	c.mu.Unlock()
	if eng == nil {
		return errors.New("mobile: engine is not connected")
	}
	return eng.SendUplink(packet)
}

// SetMode switches active engine mode ("direct", "turn", or "auto").
func (c *Controller) SetMode(mode string) error {
	c.mu.Lock()
	eng := c.engine
	c.mu.Unlock()
	if eng == nil {
		return errors.New("mobile: engine is not connected")
	}
	return eng.SetMode(transport.Mode(strings.TrimSpace(mode)))
}

// SetScreenOff passes Android interactive/Doze screen state hints to the liveness planner.
func (c *Controller) SetScreenOff(off bool) {
	c.mu.Lock()
	eng := c.engine
	c.mu.Unlock()
	if eng != nil {
		eng.SetScreenOff(off)
	}
}

// SetNetworkState informs Autopilot of physical link loss, restoration, or Wi-Fi/Cellular handoffs.
func (c *Controller) SetNetworkState(available bool, networkType string) {
	c.mu.Lock()
	eng := c.engine
	c.mu.Unlock()
	if eng != nil {
		eng.SetNetworkState(available, networkType)
	}
}

// ProbeDirect executes a single stateless 0x04 AEAD path probe and returns RTT in milliseconds.
func (c *Controller) ProbeDirect(timeoutMillis int64) (int64, error) {
	c.mu.Lock()
	eng := c.engine
	c.mu.Unlock()
	if eng == nil {
		return 0, errors.New("mobile: engine is not connected")
	}
	if timeoutMillis <= 0 {
		timeoutMillis = 3000
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutMillis)*time.Millisecond)
	defer cancel()
	rtt, err := eng.ProbeDirect(ctx)
	if err != nil {
		return 0, err
	}
	return rtt.Milliseconds(), nil
}

// StatsJson returns current engine statistics encoded as JSON.
func (c *Controller) StatsJson() string {
	c.mu.Lock()
	eng := c.engine
	c.mu.Unlock()
	if eng == nil {
		return `{"state":"stopped","configured_mode":"direct","active_transport":"direct","tx_bytes":0,"rx_bytes":0,"stream_count":0,"healthy_streams":0}`
	}
	raw, _ := json.Marshal(eng.Stats())
	return string(raw)
}

// DiagnosticsJson returns per-stream health metrics encoded as JSON array.
func (c *Controller) DiagnosticsJson() string {
	c.mu.Lock()
	eng := c.engine
	c.mu.Unlock()
	if eng == nil {
		return "[]"
	}
	raw, _ := json.Marshal(eng.Diagnostics())
	return string(raw)
}

// Stop closes the TUN reader, shuts down ClientEngine, and detaches active handles.
func (c *Controller) Stop() {
	c.mu.Lock()
	tunF := c.tunFile
	c.tunFile = nil
	doneCh := c.tunDone
	c.tunDone = nil
	eng := c.engine
	c.engine = nil
	cancel := c.engineCancel
	c.engineCancel = nil
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}

	if tunF != nil {
		_ = tunF.Close()
		if doneCh != nil {
			select {
			case <-doneCh:
			case <-time.After(500 * time.Millisecond):
			}
		}
	}
	if eng != nil {
		_ = eng.Stop()
	}
}
