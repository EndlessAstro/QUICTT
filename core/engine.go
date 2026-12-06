package core

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/EndlessAstro/QUICTT/core/obfs"
	"github.com/EndlessAstro/QUICTT/core/protocol"
	"github.com/EndlessAstro/QUICTT/core/transport"
)

// EngineState describes the lifecycle state of ClientEngine.
type EngineState string

const (
	StateStopped      EngineState = "stopped"
	StateConnecting   EngineState = "connecting"
	StateConnected    EngineState = "connected"
	StateReconnecting EngineState = "reconnecting"
	StateError        EngineState = "error"
)

// EngineStats holds aggregate telemetry for Android UI / CLI diagnostics.
type EngineStats struct {
	State           EngineState    `json:"state"`
	ConfiguredMode  transport.Mode `json:"configured_mode"`
	ActiveTransport transport.Mode `json:"active_transport"`
	AssignedIP      string         `json:"assigned_ip"`
	TxBytes         uint64         `json:"tx_bytes"`
	RxBytes         uint64         `json:"rx_bytes"`
	StreamCount     int            `json:"stream_count"`
	HealthyStreams  int            `json:"healthy_streams"`
	ConnectedSince  int64          `json:"connected_since_unix"`
}

// StreamDialFunc allows tests or custom relays to override how raw packet connections
// are established per stream slot.
type StreamDialFunc func(ctx context.Context, streamID int, mode transport.Mode, remoteAddr *net.UDPAddr, obfsKey []byte) (net.PacketConn, io.Closer, error)

// EngineConfig configures a ClientEngine instance.
type EngineConfig struct {
	Profile        protocol.Profile
	DeviceID       string
	TurnProvider   transport.TurnCredentialsProvider
	TurnTransport  string // "udp" (default) or "tcp"
	RTPPayloadType uint8  // legacy: 111 maps to audio SRTP mode, 96 to video
	SRTPMode       string // "unified" (default), "audio" or "video"
	ProtectSocket  transport.SocketProtector
	BootstrapDNS   string // Optional pre-connect DNS IP/host:port (e.g. "77.88.8.8") for whitelists
	Autopilot      transport.AutopilotConfig
	OnDownlink     func([]byte)
	OnStateChange  func(EngineState)
	OnLog          func(string)
	DialStreamFn   StreamDialFunc
}

// ClientEngine manages QUICTT sessions, obfuscation, multi-stream TURN pooling,
// comfort-noise keepalive, and mode switching.
type ClientEngine struct {
	cfg     EngineConfig
	modes   *transport.ModeManager
	pool    *transport.Pool
	gate    *transport.AllocateGate
	tlsConf *tls.Config
	obfsKey []byte

	mu             sync.Mutex
	state          EngineState
	runCtx         context.Context
	runCancel      context.CancelFunc
	sessions       []*transport.Session
	assignedCfg    protocol.AuthResponse
	connectedSince int64
	screenOff      atomic.Bool
	txBytes        atomic.Uint64
	rxBytes        atomic.Uint64
}

// NewClientEngine validates cfg and initializes a stopped ClientEngine.
func NewClientEngine(cfg EngineConfig) (*ClientEngine, error) {
	cfg.Profile.ApplyDefaults()
	if err := cfg.Profile.Validate(); err != nil {
		return nil, err
	}
	obfsKey, err := cfg.Profile.ObfsKeyBytes()
	if err != nil {
		return nil, err
	}
	tlsConf, err := transport.ClientTLSConfig(cfg.Profile.CertPin)
	if err != nil {
		return nil, err
	}
	if cfg.DeviceID == "" {
		cfg.DeviceID = "quictt-device"
	}

	return &ClientEngine{
		cfg:     cfg,
		modes:   transport.NewModeManagerWithConfig(transport.Mode(cfg.Profile.Mode), cfg.Autopilot),
		pool:    transport.NewPool(2 * time.Minute),
		gate:    transport.NewAllocateGate(200 * time.Millisecond),
		tlsConf: tlsConf,
		obfsKey: obfsKey,
		state:   StateStopped,
	}, nil
}

func (e *ClientEngine) setState(st EngineState) {
	e.mu.Lock()
	e.state = st
	cb := e.cfg.OnStateChange
	e.mu.Unlock()
	if cb != nil {
		cb(st)
	}
}

func (e *ClientEngine) logf(format string, args ...any) {
	if e.cfg.OnLog != nil {
		e.cfg.OnLog(fmt.Sprintf(format, args...))
	}
}

// Start connects the engine using the configured mode and starts liveness monitoring.
func (e *ClientEngine) Start(ctx context.Context) error {
	e.mu.Lock()
	if e.runCancel != nil {
		e.mu.Unlock()
		return errors.New("core: engine already started")
	}
	runCtx, runCancel := context.WithCancel(ctx)
	e.runCtx = runCtx
	e.runCancel = runCancel
	e.mu.Unlock()

	e.setState(StateConnecting)

	if err := e.connectActiveTransport(runCtx); err != nil {
		e.setState(StateError)
		_ = e.Stop()
		return err
	}

	go e.livenessLoop(runCtx)
	return nil
}

func (e *ClientEngine) turnAvailable() bool {
	return e.cfg.TurnProvider != nil || e.cfg.DialStreamFn != nil
}

func (e *ClientEngine) resolveRemoteAddr(ctx context.Context) (*net.UDPAddr, error) {
	addrStr := fmt.Sprintf("%s:%d", e.cfg.Profile.Host, e.cfg.Profile.Port)
	remoteAddr, err := transport.ResolveProtectedUDPAddrWithDNS(ctx, addrStr, e.cfg.ProtectSocket, e.cfg.BootstrapDNS)
	if err != nil {
		return nil, fmt.Errorf("resolve server %s: %w", addrStr, err)
	}
	return remoteAddr, nil
}

func (e *ClientEngine) connectActiveTransport(ctx context.Context) error {
	remoteAddr, err := e.resolveRemoteAddr(ctx)
	if err != nil {
		return err
	}

	active := e.modes.ActiveTransport()
	streamCount := 1
	if active == transport.ModeTurn {
		streamCount = e.cfg.Profile.TurnStreams
		if streamCount <= 0 {
			streamCount = protocol.DefaultTurnStreams
		}
	}

	needTurnCreds := active == transport.ModeTurn && e.cfg.DialStreamFn == nil
	if needTurnCreds && e.cfg.TurnProvider == nil {
		return errors.New("core: TurnProvider is required for TURN mode")
	}
	multiProvider, _ := e.cfg.TurnProvider.(transport.MultiTurnCredentialsProvider)

	var baseCreds transport.TurnCredentials
	if needTurnCreds && multiProvider == nil {
		creds, err := e.cfg.TurnProvider.GetCredentials(ctx)
		if err != nil {
			return fmt.Errorf("get TURN credentials: %w", err)
		}
		if len(creds.URLs) == 0 {
			return errors.New("core: TurnProvider returned zero TURN URLs")
		}
		baseCreds = creds
	}

	var newSessions []*transport.Session
	var senders []transport.StreamSender
	var lastErr error
	credsByStream := make(map[int]transport.TurnCredentials, streamCount)

	type streamResult struct {
		streamID int
		sess     *transport.Session
		creds    transport.TurnCredentials
		err      error
	}

	// Dial every stream in parallel. Dialing sequentially let one slow TURN
	// relay consume the whole connect budget and cancel the remaining streams
	// with a confusing "context canceled".
	results := make(chan streamResult, streamCount)
	var wg sync.WaitGroup
	for i := 0; i < streamCount; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			var streamCreds transport.TurnCredentials
			if needTurnCreds {
				if multiProvider != nil {
					fresh, credErr := e.streamCredentials(ctx, idx+1, multiProvider)
					if credErr != nil {
						e.logf("[STREAM #%d] initial credentials failed: %v", idx+1, credErr)
						results <- streamResult{streamID: idx + 1, err: credErr}
						return
					}
					streamCreds = fresh
				} else {
					streamCreds = baseCreds
				}
			}
			sess, dialErr := e.dialOneStream(ctx, idx+1, active, remoteAddr, streamCreds)
			if dialErr != nil {
				e.logf("[STREAM #%d] initial connect failed: %v", idx+1, dialErr)
				results <- streamResult{streamID: idx + 1, err: dialErr}
				return
			}
			results <- streamResult{streamID: idx + 1, sess: sess, creds: streamCreds}
		}(i)
	}
	go func() {
		wg.Wait()
		close(results)
	}()

	for res := range results {
		if res.err != nil {
			// Prefer the first real failure over the cancellation noise caused by
			// the overall connect deadline.
			if lastErr == nil || (errors.Is(lastErr, context.Canceled) && !errors.Is(res.err, context.Canceled)) {
				lastErr = res.err
			}
			continue
		}
		newSessions = append(newSessions, res.sess)
		credsByStream[res.streamID] = res.creds
	}

	// Keep stream order deterministic so the pool and logs are stable.
	sort.Slice(newSessions, func(i, j int) bool {
		return newSessions[i].ID() < newSessions[j].ID()
	})
	for _, sess := range newSessions {
		senders = append(senders, sess)
		e.startSessionReceiver(ctx, sess, active, remoteAddr, credsByStream[sess.ID()])
	}

	if len(newSessions) == 0 {
		if lastErr != nil {
			// Only a network-level TURN failure can be blamed on the server or
			// its UDP port. A credential-provider error means the profile or the
			// VK spec is wrong, so retrying the port will never help.
			networkFail := !errors.Is(lastErr, errTurnProfile)
			if active == transport.ModeTurn && networkFail && !strings.Contains(lastErr.Error(), "0x04") {
				return fmt.Errorf("%w (TURN-релей не достучался до сервера: проверьте, что quictt-server запущен и UDP-порт %d доступен из интернета — фаервол, проброс порта или CGNAT)", lastErr, e.cfg.Profile.Port)
			}
			return lastErr
		}
		return errors.New("core: failed to establish any QUICTT stream")
	}

	e.mu.Lock()
	oldSessions := e.sessions
	e.sessions = newSessions
	e.assignedCfg = newSessions[0].AuthConfig()
	if e.connectedSince == 0 {
		e.connectedSince = time.Now().Unix()
	}
	e.mu.Unlock()

	e.pool.SetStreams(senders)
	for _, old := range oldSessions {
		_ = old.Close()
	}

	e.setState(StateConnected)
	e.logf("[ENGINE] connected mode=%s streams=%d ip=%s", active, len(newSessions), e.assignedCfg.AssignedIP)
	return nil
}

// errTurnProfile marks TURN failures caused by the profile/provider rather than
// by the network. Wrapping such an error keeps the user-facing hint honest.
var errTurnProfile = errors.New("core: TURN profile is invalid")

// streamCredentials asks a multi-credential provider for a fresh set for one stream.
func (e *ClientEngine) streamCredentials(ctx context.Context, streamID int, provider transport.MultiTurnCredentialsProvider) (transport.TurnCredentials, error) {
	creds, err := provider.GetCredentialsForStream(ctx, streamID)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil && errors.Is(err, ctxErr) {
			// The overall connect deadline cancelled this stream: that is a real
			// network timeout, not a bad profile.
			return transport.TurnCredentials{}, fmt.Errorf("stream %d TURN credentials: %w", streamID, err)
		}
		return transport.TurnCredentials{}, fmt.Errorf("stream %d TURN credentials: %w: %v", streamID, errTurnProfile, err)
	}
	if len(creds.URLs) == 0 {
		return transport.TurnCredentials{}, fmt.Errorf("stream %d: %w: TURN provider returned zero URLs", streamID, errTurnProfile)
	}
	return creds, nil
}

// srtpMode resolves the masking profile. Explicit SRTPMode wins; otherwise the
// legacy RTP payload type keeps its old meaning (111 = audio, 96 = video).
func (e *ClientEngine) srtpMode() obfs.SRTPMode {
	if strings.TrimSpace(e.cfg.SRTPMode) != "" {
		return obfs.ParseSRTPMode(e.cfg.SRTPMode)
	}
	if e.cfg.RTPPayloadType == 96 {
		return obfs.SRTPModeVideo
	}
	return obfs.SRTPModeUnified
}

// preflightProbe verifies that a packet connection can reach the server and
// that the profile's obfs key matches, using the stateless 0x04/0x05 echo.
//
// It runs twice with a short per-attempt timeout: one lost datagram must not
// fail an otherwise healthy stream, but two misses mean the path is really
// unusable (firewall, wrong public IP, CGNAT or a mismatched profile).
func (e *ClientEngine) preflightProbe(ctx context.Context, conn net.PacketConn, remoteAddr *net.UDPAddr) error {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		probeCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		_, err := obfs.ProbeDirectPath(probeCtx, conn, remoteAddr, e.obfsKey)
		cancel()
		// ProbeDirectPath sets a socket deadline; clear it before QUIC takes over.
		_ = conn.SetDeadline(time.Time{})
		if err == nil {
			return nil
		}
		lastErr = err
	}
	return lastErr
}

func (e *ClientEngine) dialOneStream(
	ctx context.Context,
	streamID int,
	active transport.Mode,
	remoteAddr *net.UDPAddr,
	creds transport.TurnCredentials,
) (*transport.Session, error) {
	var pktConn net.PacketConn
	var closer io.Closer
	var err error

	if e.cfg.DialStreamFn != nil {
		pktConn, closer, err = e.cfg.DialStreamFn(ctx, streamID, active, remoteAddr, e.obfsKey)
		if err != nil {
			return nil, err
		}
	} else if active == transport.ModeTurn {
		turnAddr := creds.URLs[(streamID-1)%len(creds.URLs)]
		turnProto := e.cfg.TurnTransport
		if turnProto == "" {
			turnProto = "udp"
		}
		e.logf("[STREAM #%d] TURN allocate: relay=%s proto=%s server=%s", streamID, turnAddr, turnProto, remoteAddr)
		relay, relayCloser, dialErr := transport.DialTURNRelayWithOptions(ctx, turnAddr, creds, remoteAddr, e.gate, e.cfg.ProtectSocket, turnProto, e.cfg.BootstrapDNS)
		if dialErr != nil {
			return nil, dialErr
		}
		e.logf("[STREAM #%d] TURN allocated: local=%s server=%s", streamID, relay.LocalAddr(), remoteAddr)
		if probeErr := e.preflightProbe(ctx, relay, remoteAddr); probeErr != nil {
			_ = relayCloser.Close()
			return nil, fmt.Errorf("сервер не ответил на 0x04 эхо через TURN-релей (%v): проверьте, что quictt-server запущен, UDP-порт %d доступен из интернета и профиль создан этим сервером (obfs-ключ)", probeErr, remoteAddr.Port)
		}
		e.logf("[STREAM #%d] TURN preflight OK: server reachable, obfs key matches", streamID)
		ssrc := randomUint32()
		mode := e.srtpMode()
		srtpConn, wrapErr := obfs.WrapSRTPPacketConn(relay, ssrc, mode, e.obfsKey)
		if wrapErr != nil {
			_ = relayCloser.Close()
			return nil, wrapErr
		}
		pktConn = srtpConn
		closer = relayCloser
	} else {
		rawUDP, listenErr := transport.ListenProtectedPacket(ctx, e.cfg.ProtectSocket)
		if listenErr != nil {
			return nil, fmt.Errorf("listen udp: %w", listenErr)
		}
		_, _ = transport.TunePacketBuffers(rawUDP)
		directConn, wrapErr := obfs.WrapDirectPacketConn(rawUDP, e.obfsKey)
		if wrapErr != nil {
			_ = rawUDP.Close()
			return nil, wrapErr
		}
		_ = directConn.SendHandshakeJunk(remoteAddr, 3)
		pktConn = directConn
		closer = rawUDP
	}

	authReq := protocol.AuthRequest{
		DeviceID:  e.cfg.DeviceID,
		Token:     e.cfg.Profile.Token,
		ClientMTU: e.cfg.Profile.MTU,
		Mode:      string(active),
	}
	return transport.DialSession(ctx, streamID, pktConn, closer, remoteAddr, e.tlsConf, authReq)
}

func (e *ClientEngine) startSessionReceiver(
	ctx context.Context,
	sess *transport.Session,
	active transport.Mode,
	remoteAddr *net.UDPAddr,
	creds transport.TurnCredentials,
) {
	go func() {
		err := sess.ReceiveLoop(ctx, func(pkt []byte) {
			e.rxBytes.Add(uint64(len(pkt)))
			if e.cfg.OnDownlink != nil {
				e.cfg.OnDownlink(pkt)
			}
		})
		if err != nil && ctx.Err() == nil {
			e.logf("[STREAM #%d] receive ended: %v", sess.ID(), err)
			e.reconnectSlot(ctx, sess.ID(), active, remoteAddr, creds)
		}
	}()
}

func (e *ClientEngine) reconnectSlot(
	ctx context.Context,
	streamID int,
	active transport.Mode,
	remoteAddr *net.UDPAddr,
	creds transport.TurnCredentials,
) {
	if ctx.Err() != nil {
		return
	}
	// Only reconnect if this slot is still part of the active transport.
	if e.modes.ActiveTransport() != active {
		return
	}
	dialCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	// VK-style providers issue short-lived, single-allocation credentials, so a
	// reconnecting slot must request a fresh set instead of reusing the old one.
	if active == transport.ModeTurn && e.cfg.DialStreamFn == nil && e.cfg.TurnProvider != nil {
		if multi, ok := e.cfg.TurnProvider.(transport.MultiTurnCredentialsProvider); ok {
			if fresh, fetchErr := e.streamCredentials(dialCtx, streamID, multi); fetchErr == nil {
				creds = fresh
			} else {
				e.logf("[STREAM #%d] credentials refresh failed: %v (reusing cached)", streamID, fetchErr)
			}
		} else if fresh, fetchErr := e.cfg.TurnProvider.GetCredentials(dialCtx); fetchErr == nil && len(fresh.URLs) > 0 {
			creds = fresh
		} else if fetchErr != nil {
			e.logf("[STREAM #%d] credentials refresh failed: %v (reusing cached)", streamID, fetchErr)
		}
	}

	replacement, err := e.dialOneStream(dialCtx, streamID, active, remoteAddr, creds)
	if err != nil {
		e.logf("[STREAM #%d] reconnect failed: %v", streamID, err)
		if active == transport.ModeDirect {
			if switchedTo, changed := e.modes.ReportDirectFailure(e.turnAvailable(), time.Now()); changed {
				e.logf("[AUTOPILOT] direct failed repeatedly, switching to %s", switchedTo)
				go e.switchTransport(ctx)
			}
		}
		return
	}

	e.mu.Lock()
	replaced := false
	for i, s := range e.sessions {
		if s.ID() == streamID {
			_ = s.Close()
			e.sessions[i] = replacement
			replaced = true
			break
		}
	}
	e.mu.Unlock()

	if !replaced {
		_ = replacement.Close()
		return
	}
	e.pool.AddOrReplaceStream(replacement)
	e.startSessionReceiver(ctx, replacement, active, remoteAddr, creds)
	e.logf("[STREAM #%d] reconnected cleanly", streamID)
}

func (e *ClientEngine) switchTransport(ctx context.Context) {
	if ctx == nil || ctx.Err() != nil {
		return
	}
	e.setState(StateReconnecting)
	if err := e.connectActiveTransport(ctx); err != nil {
		e.logf("[AUTOPILOT] transport switch failed: %v", err)
		e.setState(StateError)
	}
}

// ProbeDirect sends a single stateless 0x04 AEAD path probe directly to the server
// without tearing down or modifying any active TURN or QUIC sessions.
func (e *ClientEngine) ProbeDirect(ctx context.Context) (time.Duration, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	remoteAddr, err := e.resolveRemoteAddr(ctx)
	if err != nil {
		return 0, err
	}
	rawUDP, err := transport.ListenProtectedPacket(ctx, e.cfg.ProtectSocket)
	if err != nil {
		return 0, fmt.Errorf("probe listen udp: %w", err)
	}
	defer func() { _ = rawUDP.Close() }()
	return obfs.ProbeDirectPath(ctx, rawUDP, remoteAddr, e.obfsKey)
}

// SetNetworkState informs Autopilot about physical connectivity availability and handoffs.
func (e *ClientEngine) SetNetworkState(available bool, networkType string) {
	e.modes.SetNetworkAvailable(available)
	if available {
		e.modes.NotifyNetworkChanged(time.Now())
	}
	e.logf("[NET] available=%v type=%s", available, networkType)
}

func (e *ClientEngine) livenessLoop(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	var probing atomic.Bool

	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			screenOff := e.screenOff.Load()
			e.mu.Lock()
			list := append([]*transport.Session(nil), e.sessions...)
			e.mu.Unlock()

			active := e.modes.ActiveTransport()
			for _, sess := range list {
				dec := sess.TickLiveness(now, screenOff)
				if dec.Dead {
					e.logf("[STREAM #%d] silent for %s -> replacing", sess.ID(), dec.SilentFor.Round(time.Second))
					_ = sess.Close()
					if active == transport.ModeDirect {
						if switchedTo, changed := e.modes.ReportDirectFailure(e.turnAvailable(), now); changed {
							e.logf("[AUTOPILOT] direct path lost, switching to %s", switchedTo)
							go e.switchTransport(ctx)
						}
					}
				} else if active == transport.ModeDirect && sess.State() == transport.StreamHealthy && sess.Misses() == 0 {
					e.modes.ReportDirectTrafficHealthy()
				}
			}

			if e.modes.ShouldProbeDirect(now) && probing.CompareAndSwap(false, true) {
				go func(probeTime time.Time) {
					defer probing.Store(false)
					pCtx, pCancel := context.WithTimeout(ctx, 3*time.Second)
					rtt, err := e.ProbeDirect(pCtx)
					pCancel()
					if err != nil {
						e.modes.ReportDirectProbeFailure()
						return
					}
					e.logf("[AUTOPILOT] 0x04 direct probe OK (rtt=%s)", rtt.Round(time.Millisecond))
					if switchedTo, changed := e.modes.ReportDirectProbeSuccessAt(time.Now()); changed {
						e.logf("[AUTOPILOT] direct path restored, switching back to %s", switchedTo)
						e.switchTransport(ctx)
					}
				}(now)
			}
		}
	}
}

// SendUplink routes an outbound TUN IP packet through the best healthy stream in the pool.
func (e *ClientEngine) SendUplink(ipPacket []byte) error {
	if err := e.pool.SendIPPacket(ipPacket); err != nil {
		return err
	}
	e.txBytes.Add(uint64(len(ipPacket)))
	return nil
}

// SetMode switches between manual ModeDirect, manual ModeTurn, or opt-in ModeAuto.
func (e *ClientEngine) SetMode(mode transport.Mode) error {
	_, changed := e.modes.SetConfiguredMode(mode)
	e.mu.Lock()
	ctx := e.runCtx
	e.mu.Unlock()

	if changed && ctx != nil && ctx.Err() == nil {
		e.setState(StateReconnecting)
		return e.connectActiveTransport(ctx)
	}
	return nil
}

// SetScreenOff notifies the liveness planner whether the device screen is off (Android Doze hint).
func (e *ClientEngine) SetScreenOff(off bool) {
	e.screenOff.Store(off)
}

// AssignedConfig returns the virtual IP/DNS/MTU assigned during the AUTH_OK handshake.
func (e *ClientEngine) AssignedConfig() protocol.AuthResponse {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.assignedCfg
}

// Diagnostics returns live per-stream state and RTT metrics.
func (e *ClientEngine) Diagnostics() []transport.StreamInfo {
	return e.pool.Diagnostics()
}

// Stats returns aggregate engine statistics.
func (e *ClientEngine) Stats() EngineStats {
	diags := e.pool.Diagnostics()
	healthy := 0
	for _, d := range diags {
		if d.State == transport.StreamHealthy {
			healthy++
		}
	}
	e.mu.Lock()
	st := e.state
	ip := e.assignedCfg.AssignedIP
	since := e.connectedSince
	e.mu.Unlock()

	return EngineStats{
		State:           st,
		ConfiguredMode:  e.modes.ConfiguredMode(),
		ActiveTransport: e.modes.ActiveTransport(),
		AssignedIP:      ip,
		TxBytes:         e.txBytes.Load(),
		RxBytes:         e.rxBytes.Load(),
		StreamCount:     len(diags),
		HealthyStreams:  healthy,
		ConnectedSince:  since,
	}
}

// Stop terminates all sessions and background goroutines cleanly.
func (e *ClientEngine) Stop() error {
	e.mu.Lock()
	cancel := e.runCancel
	e.runCancel = nil
	e.runCtx = nil
	sessions := e.sessions
	e.sessions = nil
	e.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	var firstErr error
	for _, s := range sessions {
		if err := s.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	e.pool.SetStreams(nil)
	e.setState(StateStopped)
	return firstErr
}

func randomUint32() uint32 {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return binary.BigEndian.Uint32(b[:])
}
