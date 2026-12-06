package daemon

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math/rand"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/EndlessAstro/QUICTT/core/obfs"
	"github.com/EndlessAstro/QUICTT/core/protocol"
	"github.com/EndlessAstro/QUICTT/core/transport"
	"github.com/EndlessAstro/QUICTT/server/config"
	"github.com/EndlessAstro/QUICTT/server/firewall"
	"github.com/EndlessAstro/QUICTT/server/tun"
	"github.com/quic-go/quic-go"
)

// sprayPriorityBytes mirrors transport.SprayPriorityBytes: small packets (TCP
// ACKs, DNS) keep a sticky downlink connection, bulk packets round-robin.
const sprayPriorityBytes = 128

// firewallWatchInterval is how often the watchdog re-checks the inbound UDP
// accept rule. Managers rebuild the INPUT chain far less often than this.
const firewallWatchInterval = 10 * time.Second

// udpSocketBuffer is the requested SO_RCVBUF/SO_SNDBUF size for the tunnel
// socket. At 50+ Mbit/s with ~1360-byte packets the server handles several
// thousand datagrams per second; the default 208 KiB buffer overflows in bursts.
const udpSocketBuffer = 4 << 20

// ActiveClientSnapshot summarizes live connection state for telemetry and Web UI.
type ActiveClientSnapshot struct {
	ClientID      string `json:"client_id"`
	Name          string `json:"name"`
	AssignedIP    string `json:"assigned_ip"`
	ActiveStreams int    `json:"active_streams"`
	Mode          string `json:"mode"`
	TxBytes       uint64 `json:"tx_bytes"`
	RxBytes       uint64 `json:"rx_bytes"`
	LastSeen      int64  `json:"last_seen"`
}

type activeConn struct {
	conn      *quic.Conn
	clientID  string
	deviceID  string
	mode      string
	ip4       [4]byte
	createdAt time.Time
	closed    atomic.Bool
}

type clientSlot struct {
	clientID string
	name     string
	ipStr    string
	conns    []*activeConn
	// downlinkIdx round-robins bulk downlink packets over conns.
	downlinkIdx int
}

type reverseFlowEntry struct {
	conn     *activeConn
	lastSeen time.Time
}

// Server runs the QUICTT dual-mode listener and routes IP packets between QUIC clients and a TUN device.
type Server struct {
	store      *config.Store
	tunDev     tun.Device
	version    string
	serverIP4  [4]byte
	dual       *obfs.DualConn
	tr         *quic.Transport
	ln         *quic.Listener
	listenAddr *net.UDPAddr

	mu           sync.RWMutex
	clientsByIP  map[[4]byte]*clientSlot
	reverseFlows map[transport.FlowKey]reverseFlowEntry

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	loggedFirstUplink   atomic.Bool
	loggedFirstDownlink atomic.Bool
	lastUplinkErrSec    atomic.Int64
	lastDownlinkErrSec  atomic.Int64

	firewallMu      sync.Mutex
	firewallPort    int
	firewallWatchOn bool
	firewallPresent atomic.Bool
	firewallChecked atomic.Bool
	firewallDetail  atomic.Value // string

	// The Web UI port gets its own watchdog: NDMS drops the TCP accept rule the
	// same way it drops the UDP one, and the panel silently becomes unreachable.
	webFirewallPort    int
	webFirewallPresent atomic.Bool
	webFirewallChecked atomic.Bool
	webFirewallDetail  atomic.Value // string
}

// NewServer constructs a Server bound to store and tunDev. Call Start(ctx) to listen.
func NewServer(store *config.Store, tunDev tun.Device, version string) (*Server, error) {
	if store == nil || tunDev == nil {
		return nil, errors.New("daemon: store and tunDev are required")
	}
	if version == "" {
		version = "dev"
	}
	cfg := store.Config()
	srvIP := net.ParseIP(cfg.ServerIP).To4()
	if srvIP == nil {
		return nil, fmt.Errorf("daemon: invalid server_ip %q", cfg.ServerIP)
	}
	var srvIP4 [4]byte
	copy(srvIP4[:], srvIP)

	return &Server{
		store:        store,
		tunDev:       tunDev,
		version:      version,
		serverIP4:    srvIP4,
		clientsByIP:  make(map[[4]byte]*clientSlot),
		reverseFlows: make(map[transport.FlowKey]reverseFlowEntry),
	}, nil
}

// Start opens the UDP socket, wraps it in DualConn, starts QUIC listening and TUN downlink routing.
func (s *Server) Start(ctx context.Context) error {
	cfg := s.store.Config()
	obfsKey, err := s.store.ObfsKeyBytes()
	if err != nil {
		return fmt.Errorf("decode obfs_key: %w", err)
	}

	network := "udp"
	if host, _, splitErr := net.SplitHostPort(cfg.ListenAddr); splitErr == nil {
		if host == "" || host == "0.0.0.0" {
			network = "udp4"
		} else if ip := net.ParseIP(host); ip != nil && ip.To4() != nil {
			network = "udp4"
		}
	}
	udpAddr, err := net.ResolveUDPAddr(network, cfg.ListenAddr)
	if err != nil {
		return fmt.Errorf("resolve listen_addr %q: %w", cfg.ListenAddr, err)
	}
	rawConn, err := net.ListenUDP(network, udpAddr)
	if err != nil {
		return fmt.Errorf("listen udp %q (%s): %w (verify port is not used by another VPN daemon)", cfg.ListenAddr, network, err)
	}
	// Large socket buffers keep a 50+ Mbit/s burst from being dropped while the
	// Go scheduler is busy. Kernels clamp the value to net.core.rmem_max, so a
	// failure here is informational only.
	if err := rawConn.SetReadBuffer(udpSocketBuffer); err != nil {
		log.Printf("[SOCKET] read buffer: %v (set net.core.rmem_max on the router for full throughput)", err)
	}
	if err := rawConn.SetWriteBuffer(udpSocketBuffer); err != nil {
		log.Printf("[SOCKET] write buffer: %v", err)
	}

	dual, err := obfs.WrapDualPacketConn(rawConn, obfsKey)
	if err != nil {
		_ = rawConn.Close()
		return err
	}

	tr := &quic.Transport{Conn: dual}
	ln, err := tr.Listen(transport.ServerTLSConfig(s.store.TLSCertificate()), transport.QUICConfig())
	if err != nil {
		_ = tr.Close()
		_ = dual.Close()
		return fmt.Errorf("quic listen: %w", err)
	}

	runCtx, cancel := context.WithCancel(ctx)
	s.ctx = runCtx
	s.cancel = cancel
	s.dual = dual
	s.tr = tr
	s.ln = ln
	s.listenAddr = rawConn.LocalAddr().(*net.UDPAddr)
	if ip := s.listenAddr.IP; ip != nil && !ip.IsUnspecified() {
		if ip.IsLoopback() || ip.IsPrivate() {
			log.Printf("[QUICTT] WARNING: listening on %s — external clients cannot reach a loopback/private address; use 0.0.0.0:%d", s.listenAddr, s.listenAddr.Port)
		}
	}

	s.wg.Add(3)
	go func() {
		defer s.wg.Done()
		s.acceptLoop(runCtx)
	}()
	go func() {
		defer s.wg.Done()
		s.tunDownlinkLoop(runCtx)
	}()
	go s.statsLoop(runCtx)

	log.Printf("[QUICTT] server listening on %s (tun=%s, tag=%s, mtu=%d)",
		s.listenAddr.String(), s.tunDev.Name(), cfg.InterfaceTag, cfg.MTU)
	return nil
}

// ListenAddr returns the actual bound UDP address (useful when listening on port 0 in tests).
func (s *Server) ListenAddr() *net.UDPAddr {
	return s.listenAddr
}

// DroppedPackets returns how many unauthenticated packets were silently discarded by DualConn.
func (s *Server) DroppedPackets() uint64 {
	if s.dual == nil {
		return 0
	}
	return s.dual.DroppedPackets()
}

// ReceivedPackets returns how many UDP datagrams reached the socket, including
// unauthenticated ones. It is the fastest way to tell "firewall blocked us"
// (zero) from "packets arrive but fail auth" (high dropped count).
func (s *Server) ReceivedPackets() uint64 {
	if s.dual == nil {
		return 0
	}
	return s.dual.ReceivedPackets()
}

// DisableFirewallWatch turns the firewall watchdog off (used with -no-firewall).
func (s *Server) DisableFirewallWatch() {
	s.firewallMu.Lock()
	s.firewallWatchOn = false
	s.firewallMu.Unlock()
}

// StartFirewallWatch keeps the inbound UDP accept rule for port in place.
//
// awg-manager and NDMS rebuild the INPUT chain on reload and drop foreign rules,
// which silently makes the tunnel unreachable while the process keeps running.
// The watchdog re-applies the rule within one interval when it disappears.
func (s *Server) StartFirewallWatch(port int) {
	if port <= 0 || port > 65535 {
		return
	}
	s.firewallMu.Lock()
	if s.firewallWatchOn && s.firewallPort == port {
		s.firewallMu.Unlock()
		return
	}
	s.firewallPort = port
	s.firewallWatchOn = true
	s.firewallMu.Unlock()

	s.refreshFirewallState(port)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.firewallWatchLoop(port)
	}()
}

func (s *Server) firewallWatchLoop(port int) {
	ticker := time.NewTicker(firewallWatchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
		}
		s.firewallMu.Lock()
		on := s.firewallWatchOn && s.firewallPort == port
		s.firewallMu.Unlock()
		if !on {
			return
		}
		if s.refreshFirewallState(port) {
			log.Printf("[FIREWALL] udp/%d accept rule disappeared (chain rebuilt?); restored it", port)
		}
	}
}

// refreshFirewallState updates the cached rule state and re-applies the rule
// when it is confirmed missing. It reports whether a restore happened.
func (s *Server) refreshFirewallState(port int) bool {
	state := firewall.RulePresent(port)
	restored := false
	if state.Checked && !state.Present {
		_, state = firewall.EnsurePort(port)
		restored = state.Present
		if !restored {
			log.Printf("[FIREWALL] udp/%d rule is missing and could not be restored: %s", port, state.Detail)
		}
	}
	s.firewallPresent.Store(state.Present)
	s.firewallChecked.Store(state.Checked)
	s.firewallDetail.Store(state.Detail)
	return restored
}

// FirewallRuleState exposes the last known firewall rule state for /api/status.
func (s *Server) FirewallRuleState() (present, checked bool, detail string) {
	present = s.firewallPresent.Load()
	checked = s.firewallChecked.Load()
	if v, ok := s.firewallDetail.Load().(string); ok {
		detail = v
	}
	return present, checked, detail
}

// StartWebFirewallWatch keeps the inbound TCP accept rule for the Web UI port
// in place. It shares the UDP watchdog interval and stops together with it.
func (s *Server) StartWebFirewallWatch(port int) {
	if port <= 0 || port > 65535 {
		return
	}
	s.firewallMu.Lock()
	if s.webFirewallPort == port {
		s.firewallMu.Unlock()
		return
	}
	s.webFirewallPort = port
	s.firewallMu.Unlock()

	s.refreshWebFirewallState(port)
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.webFirewallWatchLoop(port)
	}()
}

func (s *Server) webFirewallWatchLoop(port int) {
	ticker := time.NewTicker(firewallWatchInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
		}
		s.firewallMu.Lock()
		on := s.webFirewallPort == port
		s.firewallMu.Unlock()
		if !on {
			return
		}
		if s.refreshWebFirewallState(port) {
			log.Printf("[FIREWALL] tcp/%d accept rule (Web UI) disappeared (chain rebuilt?); restored it", port)
		}
	}
}

// refreshWebFirewallState updates the cached Web UI rule state and re-applies
// the rule when it is confirmed missing. It reports whether a restore happened.
func (s *Server) refreshWebFirewallState(port int) bool {
	state := firewall.RulePresentTCP(port)
	restored := false
	if state.Checked && !state.Present {
		_, state = firewall.EnsureTCPPort(port)
		restored = state.Present
		if !restored {
			log.Printf("[FIREWALL] tcp/%d rule (Web UI) is missing and could not be restored: %s", port, state.Detail)
		}
	}
	s.webFirewallPresent.Store(state.Present)
	s.webFirewallChecked.Store(state.Checked)
	s.webFirewallDetail.Store(state.Detail)
	return restored
}

// WebFirewallRuleState exposes the last known Web UI TCP rule state.
func (s *Server) WebFirewallRuleState() (present, checked bool, detail string) {
	present = s.webFirewallPresent.Load()
	checked = s.webFirewallChecked.Load()
	if v, ok := s.webFirewallDetail.Load().(string); ok {
		detail = v
	}
	return present, checked, detail
}

// statsLoop periodically reports UDP ingress counters so an operator can tell a
// firewall/CGNAT problem (no packets at all) from a profile/obfs mismatch
// (packets arrive but are dropped).
func (s *Server) statsLoop(ctx context.Context) {
	defer s.wg.Done()
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	var lastRx, lastDrop uint64
	noTrafficWarned := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			rx := s.ReceivedPackets()
			drop := s.DroppedPackets()
			switch {
			case rx == 0 && !noTrafficWarned:
				log.Printf("[DIAG] no UDP packets received on %s yet. If a client is trying to connect, the port is blocked (host firewall / cloud security group) or the public IP/port is wrong", s.listenAddr)
				noTrafficWarned = true
			case rx > 0 && (rx != lastRx || drop != lastDrop):
				log.Printf("[DIAG] udp received=%d dropped=%d junk=%d probe=%d active=%d", rx, drop, s.dual.JunkPackets(), s.dual.ProbePackets(), len(s.ActiveClients()))
			}
			lastRx, lastDrop = rx, drop
		}
	}
}

// ActiveClients returns a live snapshot of currently connected client devices.
func (s *Server) ActiveClients() []ActiveClientSnapshot {
	allRecords := s.store.ListClients()
	recByID := make(map[string]config.ClientRecord, len(allRecords))
	for _, r := range allRecords {
		recByID[r.ID] = r
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]ActiveClientSnapshot, 0, len(s.clientsByIP))
	for _, slot := range s.clientsByIP {
		liveCount := 0
		mode := ""
		for _, c := range slot.conns {
			if !c.closed.Load() {
				liveCount++
				mode = c.mode
			}
		}
		if liveCount == 0 {
			continue
		}
		rec := recByID[slot.clientID]
		out = append(out, ActiveClientSnapshot{
			ClientID:      slot.clientID,
			Name:          slot.name,
			AssignedIP:    slot.ipStr,
			ActiveStreams: liveCount,
			Mode:          mode,
			TxBytes:       rec.TxBytes,
			RxBytes:       rec.RxBytes,
			LastSeen:      rec.LastSeen,
		})
	}
	return out
}

func (s *Server) acceptLoop(ctx context.Context) {
	for {
		qConn, err := s.ln.Accept(ctx)
		if err != nil {
			return
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.handleConn(ctx, qConn)
		}()
	}
}

func (s *Server) handleConn(ctx context.Context, qConn *quic.Conn) {
	authCtx, cancelAuth := context.WithTimeout(ctx, 15*time.Second)
	stream, err := qConn.AcceptStream(authCtx)
	cancelAuth()
	if err != nil {
		_ = qConn.CloseWithError(1, "accept control stream")
		return
	}

	var authReq protocol.AuthRequest
	if err := protocol.ReadControlFrame(stream, &authReq); err != nil {
		_ = stream.Close()
		_ = qConn.CloseWithError(1, "invalid auth frame")
		return
	}
	if authReq.ProtocolVersion != protocol.ProtocolVersion {
		_ = protocol.WriteControlFrame(stream, protocol.DeniedResponse{
			Type:    protocol.MsgTypeDenied,
			Code:    "unsupported_version",
			Message: "unsupported protocol version",
		})
		_ = stream.Close()
		_ = qConn.CloseWithError(2, "unsupported version")
		return
	}

	rec, deniedCode := s.store.Authenticate(authReq.Token, time.Now())
	if deniedCode != "" {
		_ = protocol.WriteControlFrame(stream, protocol.DeniedResponse{
			Type:    protocol.MsgTypeDenied,
			Code:    deniedCode,
			Message: "authentication rejected: " + deniedCode,
		})
		_ = stream.Close()
		_ = qConn.CloseWithError(2, "denied: "+deniedCode)
		return
	}

	ip4Slice := net.ParseIP(rec.AssignedIP).To4()
	if ip4Slice == nil {
		_ = stream.Close()
		_ = qConn.CloseWithError(3, "invalid assigned IP")
		return
	}
	var ip4 [4]byte
	copy(ip4[:], ip4Slice)

	cfg := s.store.Config()
	effMTU := cfg.MTU
	if authReq.ClientMTU >= protocol.MinMTU && authReq.ClientMTU < effMTU {
		effMTU = authReq.ClientMTU
	}

	if err := protocol.WriteControlFrame(stream, protocol.AuthResponse{
		Type:          protocol.MsgTypeAuthOK,
		AssignedIP:    rec.AssignedIP,
		SubnetMask:    cfg.SubnetMask,
		DNSServers:    cfg.DNS,
		MTU:           effMTU,
		ServerVersion: s.version,
		KeepaliveSec:  10,
	}); err != nil {
		_ = stream.Close()
		_ = qConn.CloseWithError(1, "write auth_ok")
		return
	}
	_ = stream.Close()

	ac := &activeConn{
		conn:      qConn,
		clientID:  rec.ID,
		deviceID:  authReq.DeviceID,
		mode:      authReq.Mode,
		ip4:       ip4,
		createdAt: time.Now(),
	}
	s.registerConn(rec, ac)
	defer s.unregisterConn(ac)

	for {
		dgram, err := qConn.ReceiveDatagram(ctx)
		if err != nil {
			return
		}
		ft, payload, decErr := protocol.DecodeDatagram(dgram)
		if decErr != nil {
			continue
		}
		switch ft {
		case protocol.FrameIPPacket:
			if len(payload) < 20 || (payload[0]>>4) != 4 {
				continue
			}
			// Anti-spoofing: source IPv4 must match client's AssignedIP.
			if payload[12] != ac.ip4[0] || payload[13] != ac.ip4[1] ||
				payload[14] != ac.ip4[2] || payload[15] != ac.ip4[3] {
				continue
			}
			if fk, ok := transport.ExtractFlowKey(payload); ok {
				rev := reverseFlowKey(fk)
				// A bulk download flow is spread over several QUIC connections
				// on the uplink side. Pinning its downlink to the single
				// connection that happened to send the first packet would put
				// the whole response back on one relay, so only small flows
				// (handshakes, ACK/DNS round trips) get a sticky downlink pin.
				if len(payload) <= sprayPriorityBytes {
					s.recordReverseFlow(rev, ac)
				} else {
					s.clearReverseFlow(rev)
				}
			}
			if _, wErr := s.tunDev.WritePacket(payload); wErr == nil {
				s.store.AddTraffic(ac.clientID, uint64(len(payload)), 0)
				if s.loggedFirstUplink.CompareAndSwap(false, true) {
					dst := net.IPv4(payload[16], payload[17], payload[18], payload[19]).String()
					log.Printf("[TUN] first uplink pkt client=%s len=%d dst=%s", ac.clientID, len(payload), dst)
				}
			} else if shouldLogRateLimited(&s.lastUplinkErrSec) {
				log.Printf("[TUN] WritePacket error (client=%s len=%d): %v", ac.clientID, len(payload), wErr)
			}

		case protocol.FrameNoisePing:
			if ts, tsErr := protocol.ParseNoiseTimestamp(payload); tsErr == nil {
				pong := protocol.EncodeNoisePong(ts, 17+rand.Intn(21))
				_ = qConn.SendDatagram(pong)
			}

		case protocol.FramePathProbe:
			// Echo probe back verbatim for Autopilot path recovery checks.
			_ = qConn.SendDatagram(dgram)
		}
	}
}

func (s *Server) tunDownlinkLoop(ctx context.Context) {
	buf := make([]byte, 4096)
	for {
		n, err := s.tunDev.ReadPacket(buf)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			continue
		}
		pkt := buf[:n]
		if len(pkt) < 20 || (pkt[0]>>4) != 4 {
			continue
		}
		var dstIP4 [4]byte
		copy(dstIP4[:], pkt[16:20])

		target := s.selectConnForDownlink(dstIP4, pkt)
		if target == nil {
			continue
		}
		frame, encErr := protocol.EncodeIPPacket(pkt)
		if encErr != nil {
			continue
		}
		if err := target.conn.SendDatagram(frame); err == nil {
			s.store.AddTraffic(target.clientID, 0, uint64(len(pkt)))
			if s.loggedFirstDownlink.CompareAndSwap(false, true) {
				src := net.IPv4(pkt[12], pkt[13], pkt[14], pkt[15]).String()
				log.Printf("[TUN] first downlink pkt client=%s len=%d src=%s", target.clientID, len(pkt), src)
			}
		} else if shouldLogRateLimited(&s.lastDownlinkErrSec) {
			log.Printf("[TUN] SendDatagram error (client=%s len=%d frame=%d): %v", target.clientID, len(pkt), len(frame), err)
		}
	}
}

func (s *Server) registerConn(rec config.ClientRecord, ac *activeConn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	slot := s.clientsByIP[ac.ip4]
	if slot == nil {
		slot = &clientSlot{
			clientID: rec.ID,
			name:     rec.Name,
			ipStr:    rec.AssignedIP,
		}
		s.clientsByIP[ac.ip4] = slot
	}
	slot.conns = append(slot.conns, ac)
}

func (s *Server) unregisterConn(ac *activeConn) {
	ac.closed.Store(true)
	_ = ac.conn.CloseWithError(0, "disconnected")

	s.mu.Lock()
	defer s.mu.Unlock()
	slot := s.clientsByIP[ac.ip4]
	if slot != nil {
		kept := slot.conns[:0]
		for _, c := range slot.conns {
			if c != ac && !c.closed.Load() {
				kept = append(kept, c)
			}
		}
		slot.conns = kept
		if len(slot.conns) == 0 {
			delete(s.clientsByIP, ac.ip4)
		}
	}
	for k, v := range s.reverseFlows {
		if v.conn == ac {
			delete(s.reverseFlows, k)
		}
	}
}

func (s *Server) recordReverseFlow(rev transport.FlowKey, ac *activeConn) {
	s.mu.Lock()
	if len(s.reverseFlows) > 8192 {
		cutoff := time.Now().Add(-2 * time.Minute)
		for k, v := range s.reverseFlows {
			if v.lastSeen.Before(cutoff) {
				delete(s.reverseFlows, k)
			}
		}
	}
	s.reverseFlows[rev] = reverseFlowEntry{conn: ac, lastSeen: time.Now()}
	s.mu.Unlock()
}

func (s *Server) selectConnForDownlink(dstIP4 [4]byte, pkt []byte) *activeConn {
	fk, hasFlow := transport.ExtractFlowKey(pkt)

	s.mu.Lock()
	defer s.mu.Unlock()

	// Small packets keep the sticky reverse-flow pin (so a handshake or DNS
	// query and its answer never take different relay paths); bulk downlink is
	// spread round-robin over every live connection of the client.
	if hasFlow && len(pkt) <= sprayPriorityBytes {
		if entry, ok := s.reverseFlows[fk]; ok && entry.conn != nil && !entry.conn.closed.Load() {
			return entry.conn
		}
	}
	slot := s.clientsByIP[dstIP4]
	if slot == nil {
		return nil
	}
	if n := len(slot.conns); n > 0 {
		start := slot.downlinkIdx % n
		for i := 0; i < n; i++ {
			idx := (start + i) % n
			if !slot.conns[idx].closed.Load() {
				slot.downlinkIdx = (idx + 1) % n
				return slot.conns[idx]
			}
		}
	}
	return nil
}

// clearReverseFlow drops a sticky downlink pin, e.g. when its flow turns bulk.
func (s *Server) clearReverseFlow(rev transport.FlowKey) {
	s.mu.Lock()
	delete(s.reverseFlows, rev)
	s.mu.Unlock()
}

func shouldLogRateLimited(lastUnixSec *atomic.Int64) bool {
	now := time.Now().Unix()
	prev := lastUnixSec.Load()
	if now-prev < 5 {
		return false
	}
	return lastUnixSec.CompareAndSwap(prev, now)
}

func reverseFlowKey(fk transport.FlowKey) transport.FlowKey {
	return transport.FlowKey{
		Version: fk.Version,
		Proto:   fk.Proto,
		SrcIP:   fk.DstIP,
		DstIP:   fk.SrcIP,
		SrcPort: fk.DstPort,
		DstPort: fk.SrcPort,
	}
}

// Stop shuts down the QUIC listener, transport, TUN device, and saves config state.
func (s *Server) Stop() error {
	if s.cancel != nil {
		s.cancel()
	}
	if s.ln != nil {
		_ = s.ln.Close()
	}
	if s.tr != nil {
		_ = s.tr.Close()
	}
	if s.dual != nil {
		_ = s.dual.Close()
	}
	if s.tunDev != nil {
		_ = s.tunDev.Close()
	}
	s.wg.Wait()
	return s.store.Save()
}
