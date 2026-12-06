package daemon

import (
	"bytes"
	"context"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/EndlessAstro/QUICTT/core"
	"github.com/EndlessAstro/QUICTT/core/protocol"
	"github.com/EndlessAstro/QUICTT/server/config"
	"github.com/EndlessAstro/QUICTT/server/tun"
)

func testIPv4Packet(srcLast, dstLast byte, srcPort, dstPort uint16, marker byte) []byte {
	pkt := make([]byte, 48)
	pkt[0] = 0x45
	pkt[9] = 17
	pkt[12], pkt[13], pkt[14], pkt[15] = 10, 77, 0, srcLast
	pkt[16], pkt[17], pkt[18], pkt[19] = 203, 0, 113, dstLast
	pkt[20], pkt[21] = byte(srcPort>>8), byte(srcPort)
	pkt[22], pkt[23] = byte(dstPort>>8), byte(dstPort)
	pkt[40] = marker
	return pkt
}

func testDownlinkIPv4Packet(srcLast, dstLast byte, srcPort, dstPort uint16, marker byte) []byte {
	pkt := make([]byte, 48)
	pkt[0] = 0x45
	pkt[9] = 17
	pkt[12], pkt[13], pkt[14], pkt[15] = 203, 0, 113, srcLast
	pkt[16], pkt[17], pkt[18], pkt[19] = 10, 77, 0, dstLast
	pkt[20], pkt[21] = byte(srcPort>>8), byte(srcPort)
	pkt[22], pkt[23] = byte(dstPort>>8), byte(dstPort)
	pkt[40] = marker
	return pkt
}

func startDaemonForTest(t *testing.T) (*config.Store, *tun.MemoryDevice, *Server) {
	t.Helper()
	st, err := config.LoadOrInit(t.TempDir())
	if err != nil {
		t.Fatalf("LoadOrInit: %v", err)
	}
	if err := st.UpdateNetwork("127.0.0.1", "QUICTT", 1280); err != nil {
		t.Fatalf("UpdateNetwork: %v", err)
	}
	if err := st.SetListenAddresses("127.0.0.1:0", ""); err != nil {
		t.Fatalf("SetListenAddresses: %v", err)
	}
	mem := tun.NewMemoryDevice("memtun0", 64)
	srv, err := NewServer(st, mem, "0.2.0-test")
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	if err := srv.Start(context.Background()); err != nil {
		t.Fatalf("srv.Start: %v", err)
	}
	t.Cleanup(func() { _ = srv.Stop() })
	return st, mem, srv
}

func TestServerDaemonAuthDeniedAndOK(t *testing.T) {
	st, _, srv := startDaemonForTest(t)
	rec, err := st.AddClient("Phone-Test", 0)
	if err != nil {
		t.Fatalf("AddClient: %v", err)
	}
	uri, err := st.ClientURI(rec.ID, "127.0.0.1", "direct")
	if err != nil {
		t.Fatalf("ClientURI: %v", err)
	}
	prof, err := protocol.DecodeURI(uri)
	if err != nil {
		t.Fatalf("DecodeURI: %v", err)
	}
	prof.Port = srv.ListenAddr().Port

	// 1. Wrong token must be rejected cleanly.
	badProf := prof
	badProf.Token = "wrong-token-123"
	badEng, err := core.NewClientEngine(core.EngineConfig{Profile: badProf})
	if err != nil {
		t.Fatalf("NewClientEngine bad: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = badEng.Start(ctx)
	if err == nil || !strings.Contains(err.Error(), "wrong_token") {
		t.Fatalf("expected auth denied wrong_token, got err=%v", err)
	}

	// 2. Valid token succeeds and returns AUTH_OK config.
	goodEng, err := core.NewClientEngine(core.EngineConfig{Profile: prof})
	if err != nil {
		t.Fatalf("NewClientEngine good: %v", err)
	}
	defer func() { _ = goodEng.Stop() }()
	if err := goodEng.Start(ctx); err != nil {
		t.Fatalf("goodEng Start: %v", err)
	}
	assigned := goodEng.AssignedConfig()
	if assigned.AssignedIP != "10.77.0.2" || assigned.MTU != 1280 || len(assigned.DNSServers) == 0 || assigned.DNSServers[0] != "1.1.1.1" {
		t.Fatalf("unexpected assigned config: %+v", assigned)
	}

	// Verify active clients snapshot reports 1 connected client.
	active := srv.ActiveClients()
	if len(active) != 1 || active[0].AssignedIP != "10.77.0.2" || active[0].ActiveStreams != 1 {
		t.Fatalf("unexpected ActiveClients: %+v", active)
	}
}

func TestServerDaemonEndToEndWithClientEngine(t *testing.T) {
	st, mem, srv := startDaemonForTest(t)
	rec, err := st.AddClient("Router-E2E", 0)
	if err != nil {
		t.Fatalf("AddClient: %v", err)
	}
	uri, err := st.ClientURI(rec.ID, "127.0.0.1", "direct")
	if err != nil {
		t.Fatalf("ClientURI: %v", err)
	}
	prof, err := protocol.DecodeURI(uri)
	if err != nil {
		t.Fatalf("DecodeURI: %v", err)
	}
	prof.Port = srv.ListenAddr().Port

	downlinkCh := make(chan []byte, 16)
	eng, err := core.NewClientEngine(core.EngineConfig{
		Profile:    prof,
		DeviceID:   "pixel-test",
		OnDownlink: func(pkt []byte) { downlinkCh <- pkt },
	})
	if err != nil {
		t.Fatalf("NewClientEngine: %v", err)
	}
	defer func() { _ = eng.Stop() }()

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := eng.Start(ctx); err != nil {
		t.Fatalf("eng.Start: %v", err)
	}

	// 1. Client -> Server TUN uplink.
	upPkt := testIPv4Packet(2, 10, 51000, 443, 0xAA)
	if err := eng.SendUplink(upPkt); err != nil {
		t.Fatalf("SendUplink: %v", err)
	}
	select {
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for uplink packet on server TUN")
	default:
	}
	// Read from MemoryDevice with timeout.
	gotCh := make(chan []byte, 1)
	go func() {
		if pkt, ok := mem.ReadUplinkFromTUN(); ok {
			gotCh <- pkt
		}
	}()
	select {
	case gotUp := <-gotCh:
		if !bytes.Equal(gotUp, upPkt) {
			t.Fatalf("uplink packet mismatch")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out reading uplink from server TUN")
	}

	// 2. Spoofed source IP from client must be dropped (not written to TUN).
	spoofed := testIPv4Packet(99, 10, 51001, 443, 0xBB)
	if err := eng.SendUplink(spoofed); err != nil {
		t.Fatalf("SendUplink spoofed: %v", err)
	}
	time.Sleep(50 * time.Millisecond)
	select {
	case pkt := <-gotCh:
		t.Fatalf("expected spoofed packet to be dropped, got %d bytes", len(pkt))
	default:
	}

	// 3. Server TUN -> Client downlink (reverse 5-tuple routing).
	downPkt := testDownlinkIPv4Packet(10, 2, 443, 51000, 0xCC)
	mem.InjectDownlinkToTUN(downPkt)
	select {
	case gotDown := <-downlinkCh:
		if !bytes.Equal(gotDown, downPkt) {
			t.Fatalf("downlink packet mismatch")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for downlink on ClientEngine")
	}

	// 4. Garbage UDP scanner probe must be silently dropped (0 bytes returned).
	probe, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("ListenUDP probe: %v", err)
	}
	defer probe.Close()
	_, _ = probe.WriteToUDP([]byte("random-dpi-scanner-probe"), srv.ListenAddr())
	_ = probe.SetReadDeadline(time.Now().Add(80 * time.Millisecond))
	buf := make([]byte, 128)
	if n, _, err := probe.ReadFrom(buf); err == nil {
		t.Fatalf("expected 0 bytes response to scanner, got %d", n)
	}
	if srv.DroppedPackets() < 1 {
		t.Fatalf("expected DroppedPackets >= 1, got %d", srv.DroppedPackets())
	}
	if srv.ReceivedPackets() < 1 {
		t.Fatalf("expected ReceivedPackets >= 1, got %d", srv.ReceivedPackets())
	}
}
