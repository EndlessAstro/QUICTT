package transport

import (
	"net"
	"testing"
	"time"
)

type mockSender struct {
	id         int
	state      StreamState
	score      float64
	rttMs      float64
	misses     int
	sentCount  int
	lastPacket []byte
}

func (m *mockSender) ID() int            { return m.id }
func (m *mockSender) State() StreamState { return m.state }
func (m *mockSender) Score() float64     { return m.score }
func (m *mockSender) RTTMillis() float64 { return m.rttMs }
func (m *mockSender) Misses() int        { return m.misses }
func (m *mockSender) SendIPPacket(p []byte) error {
	m.sentCount++
	m.lastPacket = append([]byte(nil), p...)
	return nil
}

func makeFakeIPv4TCP(srcLast, dstLast byte, srcPort, dstPort uint16) []byte {
	pkt := make([]byte, 40)
	pkt[0] = 0x45
	pkt[9] = 6 // TCP
	pkt[12], pkt[13], pkt[14], pkt[15] = 10, 77, 0, srcLast
	pkt[16], pkt[17], pkt[18], pkt[19] = 203, 0, 113, dstLast
	pkt[20] = byte(srcPort >> 8)
	pkt[21] = byte(srcPort)
	pkt[22] = byte(dstPort >> 8)
	pkt[23] = byte(dstPort)
	return pkt
}

func makeFakeIPv6UDP(srcLast, dstLast byte, srcPort, dstPort uint16) []byte {
	pkt := make([]byte, 48)
	pkt[0] = 0x60
	pkt[6] = 17 // UDP
	pkt[8], pkt[23] = 0xfd, srcLast
	pkt[24], pkt[39] = 0x20, dstLast
	pkt[40] = byte(srcPort >> 8)
	pkt[41] = byte(srcPort)
	pkt[42] = byte(dstPort >> 8)
	pkt[43] = byte(dstPort)
	return pkt
}

func TestTLSCertPinVerificationAcceptsMatchAndRejectsMismatch(t *testing.T) {
	cert, pin, err := GenerateSelfSignedCert()
	if err != nil {
		t.Fatalf("GenerateSelfSignedCert: %v", err)
	}
	if len(pin) != 64 {
		t.Fatalf("pin length = %d, want 64", len(pin))
	}
	cliTLS, err := ClientTLSConfig(pin)
	if err != nil {
		t.Fatalf("ClientTLSConfig: %v", err)
	}
	if err := cliTLS.VerifyPeerCertificate(cert.Certificate, nil); err != nil {
		t.Fatalf("VerifyPeerCertificate valid pin failed: %v", err)
	}

	wrongPin := "0000000000000000000000000000000000000000000000000000000000000000"
	badTLS, err := ClientTLSConfig(wrongPin)
	if err != nil {
		t.Fatalf("ClientTLSConfig bad: %v", err)
	}
	if err := badTLS.VerifyPeerCertificate(cert.Certificate, nil); err == nil {
		t.Fatal("expected VerifyPeerCertificate to reject mismatched pin")
	}
}

func TestStandardTurnProviderParseURI(t *testing.T) {
	prov, err := NewStandardTurnProvider([]string{"turn://myuser:mypass@203.0.113.20:3478"})
	if err != nil {
		t.Fatalf("NewStandardTurnProvider: %v", err)
	}
	creds, err := prov.GetCredentials(t.Context())
	if err != nil {
		t.Fatalf("GetCredentials: %v", err)
	}
	if creds.Username != "myuser" || creds.Password != "mypass" {
		t.Fatalf("unexpected creds: %+v", creds)
	}
	if len(creds.URLs) != 1 || creds.URLs[0] != "203.0.113.20:3478" {
		t.Fatalf("unexpected URLs: %+v", creds.URLs)
	}

	// RFC 7065 single-colon TURN URIs with ?transport=udp query parameters
	prov2, err := NewStandardTurnProvider([]string{
		"turn:203.0.113.10:3478?transport=udp",
		"turns://myuser:mypass@myrouter.example.org?transport=tcp",
	})
	if err != nil {
		t.Fatalf("NewStandardTurnProvider RFC 7065: %v", err)
	}
	creds2, err := prov2.GetCredentials(t.Context())
	if err != nil {
		t.Fatalf("GetCredentials RFC 7065: %v", err)
	}
	if creds2.Username != "myuser" || creds2.Password != "mypass" ||
		len(creds2.URLs) != 2 || creds2.URLs[0] != "203.0.113.10:3478" || creds2.URLs[1] != "myrouter.example.org:5349" {
		t.Fatalf("unexpected RFC 7065 creds: %+v", creds2)
	}
}

func TestFlowKeyExtractionIPv4AndIPv6(t *testing.T) {
	p4 := makeFakeIPv4TCP(2, 10, 50001, 443)
	k4, ok := ExtractFlowKey(p4)
	if !ok || k4.Version != 4 || k4.Proto != 6 || k4.SrcPort != 50001 || k4.DstPort != 443 {
		t.Fatalf("ExtractFlowKey IPv4 failed: ok=%v key=%+v", ok, k4)
	}

	p6 := makeFakeIPv6UDP(3, 9, 12345, 8443)
	k6, ok := ExtractFlowKey(p6)
	if !ok || k6.Version != 6 || k6.Proto != 17 || k6.SrcPort != 12345 || k6.DstPort != 8443 {
		t.Fatalf("ExtractFlowKey IPv6 failed: ok=%v key=%+v", ok, k6)
	}

	if _, ok := ExtractFlowKey([]byte{0x45, 0x00}); ok {
		t.Fatal("expected false for truncated packet")
	}
}

func TestPoolSelectsLowestRTTAndPinsFlow(t *testing.T) {
	pool := NewPool(time.Minute)
	s1 := &mockSender{id: 1, state: StreamHealthy, score: 120, rttMs: 120}
	s2 := &mockSender{id: 2, state: StreamHealthy, score: 25, rttMs: 25}
	s3 := &mockSender{id: 3, state: StreamHealthy, score: 75, rttMs: 75}
	pool.SetStreams([]StreamSender{s1, s2, s3})

	pkt := makeFakeIPv4TCP(2, 10, 41000, 443)
	// First packet picks s2 (lowest score 25).
	if err := pool.SendIPPacket(pkt); err != nil {
		t.Fatalf("SendIPPacket 1: %v", err)
	}
	if s2.sentCount != 1 {
		t.Fatalf("expected s2 selected first, counts: s1=%d s2=%d s3=%d", s1.sentCount, s2.sentCount, s3.sentCount)
	}

	// Even if s1 temporarily becomes slightly faster, pinned flow stays on s2 (still Healthy) to avoid reordering.
	s1.score = 15
	s1.rttMs = 15
	if err := pool.SendIPPacket(pkt); err != nil {
		t.Fatalf("SendIPPacket 2: %v", err)
	}
	if s2.sentCount != 2 {
		t.Fatalf("expected pinned flow to stay on healthy s2, counts: s1=%d s2=%d", s1.sentCount, s2.sentCount)
	}
}

func TestPoolInstantFailoverWhenPinnedStreamDegrades(t *testing.T) {
	pool := NewPool(time.Minute)
	s1 := &mockSender{id: 1, state: StreamHealthy, score: 20, rttMs: 20}
	s2 := &mockSender{id: 2, state: StreamHealthy, score: 45, rttMs: 45}
	s3 := &mockSender{id: 3, state: StreamDead, score: 9999, rttMs: 9999}
	pool.SetStreams([]StreamSender{s1, s2, s3})

	pkt := makeFakeIPv4TCP(2, 10, 52000, 443)
	if err := pool.SendIPPacket(pkt); err != nil {
		t.Fatalf("SendIPPacket initial: %v", err)
	}
	if s1.sentCount != 1 {
		t.Fatalf("expected s1 initial send, got %d", s1.sentCount)
	}

	// Simulate s1 degrading (packet loss / high RTT miss).
	s1.state = StreamDegraded
	s1.score = 1500
	if err := pool.SendIPPacket(pkt); err != nil {
		t.Fatalf("SendIPPacket failover: %v", err)
	}
	if s2.sentCount != 1 || s1.sentCount != 1 {
		t.Fatalf("expected instant failover to s2, counts: s1=%d s2=%d s3=%d", s1.sentCount, s2.sentCount, s3.sentCount)
	}

	// Unused import check guard for net.Addr if needed later.
	var _ net.Addr
}

// bulkPkt builds a large TCP data packet for one flow, big enough to be sprayed.
func bulkPkt(srcLast, dstLast byte, srcPort uint16) []byte {
	pkt := make([]byte, 1300)
	copy(pkt, makeFakeIPv4TCP(srcLast, dstLast, srcPort, 443))
	return pkt
}

func TestPoolSpraysBulkFlowAcrossAllHealthyStreams(t *testing.T) {
	pool := NewPool(time.Minute)
	s1 := &mockSender{id: 1, state: StreamHealthy, score: 20, rttMs: 20}
	s2 := &mockSender{id: 2, state: StreamHealthy, score: 40, rttMs: 40}
	s3 := &mockSender{id: 3, state: StreamHealthy, score: 60, rttMs: 60}
	pool.SetStreams([]StreamSender{s1, s2, s3})

	pkt := bulkPkt(2, 10, 52000)
	for i := 0; i < 120; i++ {
		if err := pool.SendIPPacket(pkt); err != nil {
			t.Fatalf("SendIPPacket %d: %v", i, err)
		}
	}
	// The old behaviour pinned the whole flow to one relay; every relay must
	// now carry its share, otherwise one TURN relay caps the whole tunnel.
	for _, s := range []*mockSender{s1, s2, s3} {
		if s.sentCount == 0 {
			t.Fatalf("bulk flow never used stream %d (counts: %d/%d/%d)", s.id, s1.sentCount, s2.sentCount, s3.sentCount)
		}
	}
	if total := s1.sentCount + s2.sentCount + s3.sentCount; total != 120 {
		t.Fatalf("sent %d packets, want 120", total)
	}
}

func TestPoolKeepsSmallPacketsOnBestStream(t *testing.T) {
	pool := NewPool(time.Minute)
	fast := &mockSender{id: 1, state: StreamHealthy, score: 10, rttMs: 10}
	slow := &mockSender{id: 2, state: StreamHealthy, score: 90, rttMs: 90}
	pool.SetStreams([]StreamSender{fast, slow})

	// A pure TCP ACK is tiny: reordering it costs more than spray gains.
	ack := makeFakeIPv4TCP(2, 10, 52000, 443)
	for i := 0; i < 20; i++ {
		if err := pool.SendIPPacket(ack); err != nil {
			t.Fatalf("SendIPPacket %d: %v", i, err)
		}
	}
	if fast.sentCount != 20 || slow.sentCount != 0 {
		t.Fatalf("small packets must stay on the best stream, counts: fast=%d slow=%d", fast.sentCount, slow.sentCount)
	}
}

func TestPoolSpraysOnlyAfterFlowRampUp(t *testing.T) {
	pool := NewPool(time.Minute)
	s1 := &mockSender{id: 1, state: StreamHealthy, score: 20}
	s2 := &mockSender{id: 2, state: StreamHealthy, score: 40}
	pool.SetStreams([]StreamSender{s1, s2})

	pkt := bulkPkt(2, 10, 52000)
	// First packet pins to the best stream (s1) with budget 1.
	if err := pool.SendIPPacket(pkt); err != nil {
		t.Fatalf("SendIPPacket: %v", err)
	}
	if s1.sentCount != 1 || s2.sentCount != 0 {
		t.Fatalf("first packet must go to the best stream, counts: s1=%d s2=%d", s1.sentCount, s2.sentCount)
	}

	// Fill the handshake budget on s1, then the flow becomes bulk and sprays.
	for i := 0; i < sprayFlowBudget; i++ {
		if err := pool.SendIPPacket(pkt); err != nil {
			t.Fatalf("SendIPPacket %d: %v", i, err)
		}
	}
	if s2.sentCount == 0 {
		t.Fatal("flow past its ramp-up budget must start spraying across streams")
	}
}

func TestPoolNeverSpraysToDeadStreams(t *testing.T) {
	pool := NewPool(time.Minute)
	alive := &mockSender{id: 1, state: StreamHealthy, score: 20}
	dead := &mockSender{id: 2, state: StreamDead, score: 9999}
	degraded := &mockSender{id: 3, state: StreamDegraded, score: 500}
	pool.SetStreams([]StreamSender{alive, dead, degraded})

	pkt := bulkPkt(2, 10, 52000)
	for i := 0; i < 40; i++ {
		if err := pool.SendIPPacket(pkt); err != nil {
			t.Fatalf("SendIPPacket %d: %v", i, err)
		}
	}
	if dead.sentCount != 0 {
		t.Fatalf("spray must skip dead streams, got %d", dead.sentCount)
	}
	if degraded.sentCount != 0 {
		t.Fatalf("spray must skip degraded streams while a healthy one exists, got %d", degraded.sentCount)
	}
	if alive.sentCount != 40 {
		t.Fatalf("alive stream sent %d, want 40", alive.sentCount)
	}
}
