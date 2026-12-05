package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"io"
	"math/big"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EndlessAstro/QUICTT/core/obfs"
	"github.com/EndlessAstro/QUICTT/core/protocol"
	"github.com/EndlessAstro/QUICTT/core/transport"
	"github.com/quic-go/quic-go"
)

type testEchoServer struct {
	addr       *net.UDPAddr
	directConn *obfs.DirectConn
	tr         *quic.Transport
	listener   *quic.Listener
	cancel     context.CancelFunc
}

func startTestEchoServer(t *testing.T, obfsKey []byte, expectedToken string) (*testEchoServer, string) {
	t.Helper()
	cert, pin, err := transport.GenerateSelfSignedCert()
	if err != nil {
		t.Fatalf("GenerateSelfSignedCert: %v", err)
	}
	udpConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("ListenUDP: %v", err)
	}
	directConn, err := obfs.WrapDirectPacketConn(udpConn, obfsKey)
	if err != nil {
		_ = udpConn.Close()
		t.Fatalf("WrapDirectPacketConn: %v", err)
	}
	tr := &quic.Transport{Conn: directConn}
	ln, err := tr.Listen(transport.ServerTLSConfig(cert), transport.QUICConfig())
	if err != nil {
		_ = tr.Close()
		_ = directConn.Close()
		t.Fatalf("quic Listen: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	srv := &testEchoServer{
		addr:       udpConn.LocalAddr().(*net.UDPAddr),
		directConn: directConn,
		tr:         tr,
		listener:   ln,
		cancel:     cancel,
	}
	t.Cleanup(func() {
		cancel()
		_ = ln.Close()
		_ = tr.Close()
		_ = directConn.Close()
	})

	go func() {
		for {
			qConn, err := ln.Accept(ctx)
			if err != nil {
				return
			}
			go serveEchoConn(ctx, qConn, expectedToken)
		}
	}()

	return srv, pin
}

func serveEchoConn(ctx context.Context, qConn *quic.Conn, expectedToken string) {
	stream, err := qConn.AcceptStream(ctx)
	if err != nil {
		return
	}
	var authReq protocol.AuthRequest
	if err := protocol.ReadControlFrame(stream, &authReq); err != nil {
		_ = qConn.CloseWithError(1, "bad auth")
		return
	}
	if authReq.Token != expectedToken {
		_ = protocol.WriteControlFrame(stream, protocol.DeniedResponse{
			Type:    protocol.MsgTypeDenied,
			Code:    "wrong_token",
			Message: "invalid token",
		})
		_ = stream.Close()
		_ = qConn.CloseWithError(2, "denied")
		return
	}
	_ = protocol.WriteControlFrame(stream, protocol.AuthResponse{
		Type:          protocol.MsgTypeAuthOK,
		AssignedIP:    "10.77.0.2",
		SubnetMask:    "255.255.255.0",
		DNSServers:    []string{"10.77.0.1"},
		MTU:           1280,
		ServerVersion: "0.1.0-test",
		KeepaliveSec:  10,
	})
	_ = stream.Close()

	for {
		dgram, err := qConn.ReceiveDatagram(ctx)
		if err != nil {
			return
		}
		ft, payload, err := protocol.DecodeDatagram(dgram)
		if err != nil {
			continue
		}
		switch ft {
		case protocol.FrameIPPacket:
			echo, err := protocol.EncodeIPPacket(payload)
			if err == nil {
				_ = qConn.SendDatagram(echo)
			}
		case protocol.FrameNoisePing:
			if ts, err := protocol.ParseNoiseTimestamp(payload); err == nil {
				pong := protocol.EncodeNoisePong(ts, 20)
				_ = qConn.SendDatagram(pong)
			}
		}
	}
}

func sampleIPv4Packet(seq byte) []byte {
	pkt := make([]byte, 48)
	pkt[0] = 0x45
	pkt[9] = 17
	pkt[12], pkt[13], pkt[14], pkt[15] = 10, 77, 0, 2
	pkt[16], pkt[17], pkt[18], pkt[19] = 203, 0, 113, 10
	pkt[20], pkt[21] = 0x9c, 0x40
	pkt[22], pkt[23] = 0x01, 0xbb
	pkt[40] = seq
	return pkt
}

// udpRelayForwarder simulates an independent TURN relay forwarding UDP packets between
// one client socket and the QUICTT server, so killing it simulates a relay drop.
type udpRelayForwarder struct {
	pc        *net.UDPConn
	target    *net.UDPAddr
	mu        sync.Mutex
	client    *net.UDPAddr
	closed    bool
	closeOnce sync.Once
}

func startUDPRelayForwarder(t *testing.T, serverAddr *net.UDPAddr) *udpRelayForwarder {
	t.Helper()
	pc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("ListenUDP forwarder: %v", err)
	}
	toServer, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		_ = pc.Close()
		t.Fatalf("ListenUDP forwarder uplink: %v", err)
	}
	f := &udpRelayForwarder{pc: pc, target: serverAddr}
	t.Cleanup(func() {
		f.Close()
		_ = toServer.Close()
	})

	// Client -> Forwarder -> Server
	go func() {
		buf := make([]byte, 4096)
		for {
			n, cliAddr, err := pc.ReadFromUDP(buf)
			if err != nil {
				return
			}
			f.mu.Lock()
			if f.closed {
				f.mu.Unlock()
				return
			}
			f.client = cliAddr
			f.mu.Unlock()
			_, _ = toServer.WriteToUDP(buf[:n], serverAddr)
		}
	}()

	// Server -> Forwarder -> Client
	go func() {
		buf := make([]byte, 4096)
		for {
			n, _, err := toServer.ReadFromUDP(buf)
			if err != nil {
				return
			}
			f.mu.Lock()
			cli := f.client
			closed := f.closed
			f.mu.Unlock()
			if closed {
				return
			}
			if cli != nil {
				_, _ = pc.WriteToUDP(buf[:n], cli)
			}
		}
	}()

	return f
}

func (f *udpRelayForwarder) Addr() *net.UDPAddr {
	return f.pc.LocalAddr().(*net.UDPAddr)
}

func (f *udpRelayForwarder) Close() {
	f.closeOnce.Do(func() {
		f.mu.Lock()
		f.closed = true
		f.mu.Unlock()
		_ = f.pc.Close()
	})
}

func TestEngineE2EDirectStealthAndSilentDrop(t *testing.T) {
	obfsKey := make([]byte, 32)
	_, _ = rand.Read(obfsKey)
	const token = "e2e-secret-token"

	srv, pin := startTestEchoServer(t, obfsKey, token)

	received := make(chan []byte, 32)
	eng, err := NewClientEngine(EngineConfig{
		Profile: protocol.Profile{
			V:       1,
			Name:    "Local Test",
			Host:    "127.0.0.1",
			Port:    srv.addr.Port,
			Token:   token,
			ObfsKey: hex.EncodeToString(obfsKey),
			CertPin: pin,
			Mode:    "direct",
			MTU:     1280,
		},
		DeviceID:   "test-phone-1",
		OnDownlink: func(pkt []byte) { received <- pkt },
	})
	if err != nil {
		t.Fatalf("NewClientEngine: %v", err)
	}
	defer func() { _ = eng.Stop() }()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := eng.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	assigned := eng.AssignedConfig()
	if assigned.AssignedIP != "10.77.0.2" || assigned.MTU != 1280 {
		t.Fatalf("unexpected assigned config: %+v", assigned)
	}

	// Send 10 valid IPv4 packets and verify all 10 echo back.
	for i := byte(1); i <= 10; i++ {
		want := sampleIPv4Packet(i)
		if err := eng.SendUplink(want); err != nil {
			t.Fatalf("SendUplink %d: %v", i, err)
		}
		select {
		case got := <-received:
			if !bytes.Equal(got, want) {
				t.Fatalf("packet %d mismatch", i)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for packet %d", i)
		}
	}

	// Active probing resistance: garbage UDP packet sent directly to server port gets 0 bytes back.
	probeSock, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("ListenUDP probe: %v", err)
	}
	defer probeSock.Close()
	if _, err := probeSock.WriteToUDP([]byte("GET / HTTP/1.1\r\n\r\n"), srv.addr); err != nil {
		t.Fatalf("probe WriteToUDP: %v", err)
	}
	_ = probeSock.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	tmp := make([]byte, 256)
	if n, _, err := probeSock.ReadFrom(tmp); err == nil {
		t.Fatalf("expected silent drop (0 bytes), got %d bytes", n)
	}
	if srv.directConn.DroppedPackets() < 1 {
		t.Fatalf("expected server DroppedPackets >= 1, got %d", srv.directConn.DroppedPackets())
	}
}

func TestEngineE2EMultiStreamFailover(t *testing.T) {
	obfsKey := make([]byte, 32)
	_, _ = rand.Read(obfsKey)
	const token = "e2e-turn-token"

	srv, pin := startTestEchoServer(t, obfsKey, token)
	fwd1 := startUDPRelayForwarder(t, srv.addr)
	fwd2 := startUDPRelayForwarder(t, srv.addr)
	relays := []*udpRelayForwarder{fwd1, fwd2}

	received := make(chan []byte, 32)
	eng, err := NewClientEngine(EngineConfig{
		Profile: protocol.Profile{
			V:           1,
			Name:        "Multi-Relay Failover",
			Host:        "127.0.0.1",
			Port:        srv.addr.Port,
			Token:       token,
			ObfsKey:     hex.EncodeToString(obfsKey),
			CertPin:     pin,
			Mode:        "turn",
			MTU:         1280,
			TurnStreams: 2,
		},
		DeviceID:   "test-phone-2",
		OnDownlink: func(pkt []byte) { received <- pkt },
		DialStreamFn: func(ctx context.Context, streamID int, mode transport.Mode, _ *net.UDPAddr, key []byte) (net.PacketConn, io.Closer, error) {
			fwd := relays[(streamID-1)%len(relays)]
			raw, err := net.ListenPacket("udp4", "127.0.0.1:0")
			if err != nil {
				return nil, nil, err
			}
			// Route all writes through this relay forwarder's local address by wrapping WriteTo target.
			pc := &fixedTargetPacketConn{PacketConn: raw, target: fwd.Addr()}
			dc, err := obfs.WrapDirectPacketConn(pc, key)
			if err != nil {
				_ = raw.Close()
				return nil, nil, err
			}
			return dc, raw, nil
		},
	})
	if err != nil {
		t.Fatalf("NewClientEngine: %v", err)
	}
	defer func() { _ = eng.Stop() }()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := eng.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}

	if stats := eng.Stats(); stats.StreamCount != 2 || stats.HealthyStreams != 2 {
		t.Fatalf("expected 2 healthy streams, got %+v", stats)
	}

	// Send first 3 packets.
	for i := byte(1); i <= 3; i++ {
		want := sampleIPv4Packet(i)
		if err := eng.SendUplink(want); err != nil {
			t.Fatalf("SendUplink before failover %d: %v", i, err)
		}
		select {
		case got := <-received:
			if !bytes.Equal(got, want) {
				t.Fatalf("packet %d mismatch", i)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for packet %d", i)
		}
	}

	// Kill relay #1 and mark stream #1 dead/degraded to verify instant failover to relay #2.
	fwd1.Close()
	eng.mu.Lock()
	eng.sessions[0].SetState(transport.StreamDead)
	eng.mu.Unlock()

	for i := byte(10); i <= 14; i++ {
		want := sampleIPv4Packet(i)
		if err := eng.SendUplink(want); err != nil {
			t.Fatalf("SendUplink after failover %d: %v", i, err)
		}
		select {
		case got := <-received:
			if !bytes.Equal(got, want) {
				t.Fatalf("failover packet %d mismatch", i)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for failover packet %d", i)
		}
	}

	// Unused big.Int guard if needed.
	_ = big.NewInt(0)
}

type fixedTargetPacketConn struct {
	net.PacketConn
	target net.Addr
}

func (c *fixedTargetPacketConn) WriteTo(p []byte, _ net.Addr) (int, error) {
	return c.PacketConn.WriteTo(p, c.target)
}

func startDualEchoServer(t *testing.T, obfsKey []byte, expectedToken string) (*net.UDPAddr, *obfs.DualConn, string) {
	t.Helper()
	cert, pin, err := transport.GenerateSelfSignedCert()
	if err != nil {
		t.Fatalf("GenerateSelfSignedCert: %v", err)
	}
	udpConn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("ListenUDP: %v", err)
	}
	dualConn, err := obfs.WrapDualPacketConn(udpConn, obfsKey)
	if err != nil {
		_ = udpConn.Close()
		t.Fatalf("WrapDualPacketConn: %v", err)
	}
	tr := &quic.Transport{Conn: dualConn}
	ln, err := tr.Listen(transport.ServerTLSConfig(cert), transport.QUICConfig())
	if err != nil {
		_ = tr.Close()
		_ = dualConn.Close()
		t.Fatalf("quic Listen: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		_ = ln.Close()
		_ = tr.Close()
		_ = dualConn.Close()
	})
	go func() {
		for {
			qConn, err := ln.Accept(ctx)
			if err != nil {
				return
			}
			go serveEchoConn(ctx, qConn, expectedToken)
		}
	}()
	return udpConn.LocalAddr().(*net.UDPAddr), dualConn, pin
}

func TestEngineAutopilotFallbackAndDirectProbeRecovery(t *testing.T) {
	obfsKey := make([]byte, 32)
	_, _ = rand.Read(obfsKey)
	const token = "e2e-auto-token"

	srvAddr, dualConn, pin := startDualEchoServer(t, obfsKey, token)
	turnRelay := startUDPRelayForwarder(t, srvAddr)

	var directBlocked atomic.Bool
	received := make(chan []byte, 32)

	eng, err := NewClientEngine(EngineConfig{
		Profile: protocol.Profile{
			V:           1,
			Name:        "Autopilot Test",
			Host:        "127.0.0.1",
			Port:        srvAddr.Port,
			Token:       token,
			ObfsKey:     hex.EncodeToString(obfsKey),
			CertPin:     pin,
			Mode:        "auto",
			MTU:         1280,
			TurnStreams: 2,
		},
		DeviceID: "test-auto-device",
		Autopilot: transport.AutopilotConfig{
			FailThreshold:      2,
			RecoverThreshold:   2,
			ProbeInterval:      120 * time.Millisecond,
			FastVerifyInterval: 80 * time.Millisecond,
			SwitchCooldown:     50 * time.Millisecond,
		},
		OnDownlink: func(pkt []byte) { received <- pkt },
		DialStreamFn: func(ctx context.Context, streamID int, mode transport.Mode, remoteAddr *net.UDPAddr, key []byte) (net.PacketConn, io.Closer, error) {
			raw, err := net.ListenPacket("udp4", "127.0.0.1:0")
			if err != nil {
				return nil, nil, err
			}
			if mode == transport.ModeTurn {
				pc := &fixedTargetPacketConn{PacketConn: raw, target: turnRelay.Addr()}
				dc, wrapErr := obfs.WrapDirectPacketConn(pc, key)
				if wrapErr != nil {
					_ = raw.Close()
					return nil, nil, wrapErr
				}
				return dc, raw, nil
			}
			if directBlocked.Load() {
				_ = raw.Close()
				return nil, nil, context.DeadlineExceeded
			}
			dc, wrapErr := obfs.WrapDirectPacketConn(raw, key)
			if wrapErr != nil {
				_ = raw.Close()
				return nil, nil, wrapErr
			}
			return dc, raw, nil
		},
	})
	if err != nil {
		t.Fatalf("NewClientEngine: %v", err)
	}
	defer func() { _ = eng.Stop() }()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := eng.Start(ctx); err != nil {
		t.Fatalf("Start: %v", err)
	}
	if st := eng.Stats(); st.ActiveTransport != transport.ModeDirect {
		t.Fatalf("expected initial ActiveTransport=direct, got %s", st.ActiveTransport)
	}

	// Simulate whitelist blocking direct UDP: close current session and block direct dials.
	directBlocked.Store(true)
	now := time.Now()
	if switched, changed := eng.modes.ReportDirectFailure(true, now); changed || switched != transport.ModeDirect {
		t.Fatalf("expected hold on failure #1")
	}
	if switched, changed := eng.modes.ReportDirectFailure(true, now.Add(10*time.Millisecond)); !changed || switched != transport.ModeTurn {
		t.Fatalf("expected switch to TURN on failure #2")
	}
	eng.switchTransport(ctx)

	if st := eng.Stats(); st.ActiveTransport != transport.ModeTurn || st.StreamCount != 2 {
		t.Fatalf("expected ActiveTransport=turn with 2 streams, got %+v", st)
	}

	// Confirm traffic flows cleanly over TURN.
	pkt := sampleIPv4Packet(42)
	if err := eng.SendUplink(pkt); err != nil {
		t.Fatalf("SendUplink over TURN: %v", err)
	}
	select {
	case got := <-received:
		if !bytes.Equal(got, pkt) {
			t.Fatalf("TURN echo mismatch")
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for TURN echo")
	}

	// Unblock direct UDP and run stateless 0x04 probe twice (via engine ProbeDirect) to recover to Direct.
	directBlocked.Store(false)
	for i := 0; i < 2; i++ {
		time.Sleep(100 * time.Millisecond)
		rtt, err := eng.ProbeDirect(ctx)
		if err != nil {
			t.Fatalf("ProbeDirect #%d: %v", i+1, err)
		}
		if rtt > time.Second {
			t.Fatalf("unexpected loopback RTT: %v", rtt)
		}
		if switched, changed := eng.modes.ReportDirectProbeSuccessAt(time.Now()); changed {
			if switched != transport.ModeDirect {
				t.Fatalf("unexpected switch target %s", switched)
			}
			eng.switchTransport(ctx)
		}
	}

	if st := eng.Stats(); st.ActiveTransport != transport.ModeDirect {
		t.Fatalf("expected recovery to direct, got %s", st.ActiveTransport)
	}
	if dualConn.ProbePackets() < 2 {
		t.Fatalf("expected server ProbePackets >= 2, got %d", dualConn.ProbePackets())
	}
}
