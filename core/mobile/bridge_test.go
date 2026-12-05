package mobile

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/EndlessAstro/QUICTT/core/obfs"
	"github.com/EndlessAstro/QUICTT/core/protocol"
	"github.com/EndlessAstro/QUICTT/core/transport"
	"github.com/quic-go/quic-go"
)

type testListener struct {
	mu     sync.Mutex
	states []string
	logs   []string
}

func (l *testListener) OnStateChanged(state string) {
	l.mu.Lock()
	l.states = append(l.states, state)
	l.mu.Unlock()
}

func (l *testListener) OnLog(line string) {
	l.mu.Lock()
	l.logs = append(l.logs, line)
	l.mu.Unlock()
}

type testSink struct {
	ch chan []byte
}

func (s *testSink) WritePacket(pkt []byte) error {
	cp := make([]byte, len(pkt))
	copy(cp, pkt)
	s.ch <- cp
	return nil
}

func startMobileLoopbackServer(t *testing.T, obfsKey []byte, expectedToken string) (*net.UDPAddr, string) {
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
			go func(c *quic.Conn) {
				st, err := c.AcceptStream(ctx)
				if err != nil {
					return
				}
				var req protocol.AuthRequest
				if err := protocol.ReadControlFrame(st, &req); err != nil || req.Token != expectedToken {
					_ = c.CloseWithError(2, "denied")
					return
				}
				_ = protocol.WriteControlFrame(st, protocol.AuthResponse{
					Type:          protocol.MsgTypeAuthOK,
					AssignedIP:    "10.77.0.5",
					SubnetMask:    "255.255.255.0",
					DNSServers:    []string{"10.77.0.1"},
					MTU:           1280,
					ServerVersion: "0.1.0-mobile-test",
					KeepaliveSec:  10,
				})
				_ = st.Close()
				for {
					d, err := c.ReceiveDatagram(ctx)
					if err != nil {
						return
					}
					ft, p, err := protocol.DecodeDatagram(d)
					if err == nil && ft == protocol.FrameIPPacket {
						if echo, err := protocol.EncodeIPPacket(p); err == nil {
							_ = c.SendDatagram(echo)
						}
					}
				}
			}(qConn)
		}
	}()
	return udpConn.LocalAddr().(*net.UDPAddr), pin
}

func TestParseTurnCredentialsString(t *testing.T) {
	c1, err := parseTurnCredentialsString(`{"urls":["turn:203.0.113.10:3478"],"username":"u1","password":"p1","ttl_sec":60}`)
	if err != nil || c1.Username != "u1" || len(c1.URLs) != 1 || c1.URLs[0] != "203.0.113.10:3478" {
		t.Fatalf("unexpected JSON parse: %+v err=%v", c1, err)
	}
	c2, err := parseTurnCredentialsString("turn://alice:secret@myrouter.example.org:3478\nturn://alice:secret@203.0.113.10:3478")
	if err != nil || c2.Username != "alice" || c2.Password != "secret" || len(c2.URLs) != 2 {
		t.Fatalf("unexpected URI list parse: %+v err=%v", c2, err)
	}
}

func TestVKSpecAcceptsMultipleLinksAndCaches(t *testing.T) {
	adapter := &turnProviderAdapter{}

	first, ok, err := adapter.vkProviderFor(`{"vk_call_links":["abc123","https://vk.com/call/join/def456"]}`)
	if err != nil || !ok || first == nil {
		t.Fatalf("vk_call_links: ok=%v err=%v", ok, err)
	}
	again, ok, err := adapter.vkProviderFor(`{"vk_call_links":["abc123","https://vk.com/call/join/def456"]}`)
	if err != nil || !ok || again != first {
		t.Fatalf("provider must be cached for the same spec: ok=%v err=%v", ok, err)
	}
	legacy, ok, err := adapter.vkProviderFor("{\"vk_call_link\":\"abc123\\nhttps://vk.com/call/join/def456\"}")
	if err != nil || !ok || legacy == first {
		t.Fatalf("newline form must parse as a different cache key: ok=%v err=%v", ok, err)
	}
	if _, ok, err := adapter.vkProviderFor(`{"vk_call_links":["abc123","token=leak"]}`); !ok || err == nil {
		t.Fatalf("token inside a link list must be rejected: ok=%v err=%v", ok, err)
	}
	if _, ok, _ := adapter.vkProviderFor(`{"urls":["turn:203.0.113.10:3478"]}`); ok {
		t.Fatal("regular TURN JSON must not be treated as a VK spec")
	}
}

func TestControllerConnectPacketSinkProbeAndStop(t *testing.T) {
	obfsKey := make([]byte, 32)
	_, _ = rand.Read(obfsKey)
	const token = "mobile-secret-token"
	srvAddr, pin := startMobileLoopbackServer(t, obfsKey, token)

	uri, err := protocol.EncodeURI(protocol.Profile{
		V:       1,
		Name:    "Mobile Loopback",
		Host:    "127.0.0.1",
		Port:    srvAddr.Port,
		Token:   token,
		ObfsKey: hex.EncodeToString(obfsKey),
		CertPin: pin,
		Mode:    "direct",
		MTU:     1280,
	})
	if err != nil {
		t.Fatalf("EncodeURI: %v", err)
	}

	parsedJSON, err := ParseProfile(uri)
	if err != nil {
		t.Fatalf("ParseProfile: %v", err)
	}
	var parsed protocol.Profile
	if err := json.Unmarshal([]byte(parsedJSON), &parsed); err != nil || parsed.Name != "Mobile Loopback" {
		t.Fatalf("unexpected ParseProfile output: %s err=%v", parsedJSON, err)
	}

	listener := &testListener{}
	sink := &testSink{ch: make(chan []byte, 8)}
	ctrl := NewController(listener, nil, nil)
	ctrl.AttachPacketSink(sink)
	defer ctrl.Stop()

	cfgJSON, err := ctrl.Connect(uri, "")
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	var auth authSummaryJSON
	if err := json.Unmarshal([]byte(cfgJSON), &auth); err != nil || auth.AssignedIP != "10.77.0.5" || auth.PrefixLen != 24 {
		t.Fatalf("unexpected Connect JSON: %s err=%v", cfgJSON, err)
	}

	pkt := make([]byte, 40)
	pkt[0] = 0x45
	pkt[9] = 17
	pkt[12], pkt[13], pkt[14], pkt[15] = 10, 77, 0, 5
	pkt[16], pkt[17], pkt[18], pkt[19] = 203, 0, 113, 10
	pkt[30] = 0x5A
	if err := ctrl.PushOutboundPacket(pkt); err != nil {
		t.Fatalf("PushOutboundPacket: %v", err)
	}

	select {
	case got := <-sink.ch:
		if !bytes.Equal(got, pkt) {
			t.Fatalf("sink packet mismatch")
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for downlink packet")
	}

	rttMs, err := ctrl.ProbeDirect(2000)
	if err != nil || rttMs < 0 {
		t.Fatalf("ProbeDirect failed: rttMs=%d err=%v", rttMs, err)
	}

	if stats := ctrl.StatsJson(); len(stats) == 0 {
		t.Fatalf("empty StatsJson")
	}
	if diag := ctrl.DiagnosticsJson(); len(diag) < 2 {
		t.Fatalf("unexpected DiagnosticsJson: %s", diag)
	}

	ctrl.SetScreenOff(true)
	ctrl.SetNetworkState(true, "wifi")
	ctrl.Stop()

	if st := ctrl.StatsJson(); st == "" {
		t.Fatalf("expected non-empty StatsJson after Stop")
	}
}
