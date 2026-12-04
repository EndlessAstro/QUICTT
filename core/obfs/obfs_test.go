package obfs

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"net"
	"testing"
	"time"
)

func testKey(fill byte) []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = fill + byte(i)
	}
	return k
}

func listenLocalUDP(t *testing.T) *net.UDPConn {
	t.Helper()
	pc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	if err != nil {
		t.Fatalf("ListenUDP: %v", err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	return pc
}

func TestDirectObfsRoundTrip(t *testing.T) {
	srvRaw := listenLocalUDP(t)
	cliRaw := listenLocalUDP(t)
	key := testKey(0x10)

	srv, err := WrapDirectPacketConn(srvRaw, key)
	if err != nil {
		t.Fatalf("WrapDirectPacketConn srv: %v", err)
	}
	cli, err := WrapDirectPacketConn(cliRaw, key)
	if err != nil {
		t.Fatalf("WrapDirectPacketConn cli: %v", err)
	}

	payload := []byte("hello-quictt-direct-stealth")
	if _, err := cli.WriteTo(payload, srvRaw.LocalAddr()); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}

	_ = srv.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 2048)
	n, from, err := srv.ReadFrom(buf)
	if err != nil {
		t.Fatalf("ReadFrom: %v", err)
	}
	if !bytes.Equal(buf[:n], payload) {
		t.Fatalf("got %q, want %q", buf[:n], payload)
	}
	if from.String() != cliRaw.LocalAddr().String() {
		t.Fatalf("from = %s, want %s", from, cliRaw.LocalAddr())
	}
}

func TestDirectObfsSilentDropOnGarbageAndWrongKey(t *testing.T) {
	srvRaw := listenLocalUDP(t)
	scannerRaw := listenLocalUDP(t)
	wrongCliRaw := listenLocalUDP(t)

	srv, err := WrapDirectPacketConn(srvRaw, testKey(0x20))
	if err != nil {
		t.Fatalf("WrapDirectPacketConn srv: %v", err)
	}
	wrongCli, err := WrapDirectPacketConn(wrongCliRaw, testKey(0x99))
	if err != nil {
		t.Fatalf("WrapDirectPacketConn wrongCli: %v", err)
	}

	// Send garbage bytes directly from raw scanner socket.
	garbage := make([]byte, 64)
	_, _ = rand.Read(garbage)
	if _, err := scannerRaw.WriteTo(garbage, srvRaw.LocalAddr()); err != nil {
		t.Fatalf("scanner WriteTo: %v", err)
	}
	// Send valid packet encrypted with wrong key.
	if _, err := wrongCli.WriteTo([]byte("wrong-key-probe"), srvRaw.LocalAddr()); err != nil {
		t.Fatalf("wrongCli WriteTo: %v", err)
	}

	// Read with short deadline: ReadFrom must discard both silently and time out.
	_ = srv.SetReadDeadline(time.Now().Add(120 * time.Millisecond))
	buf := make([]byte, 2048)
	_, _, err = srv.ReadFrom(buf)
	if err == nil {
		t.Fatal("expected timeout error when only garbage/wrong-key packets arrived")
	}
	if got := srv.DroppedPackets(); got < 2 {
		t.Fatalf("DroppedPackets = %d, want >= 2", got)
	}

	// Ensure server sent ZERO bytes back to scanner or wrong-key client.
	_ = scannerRaw.SetReadDeadline(time.Now().Add(80 * time.Millisecond))
	tmp := make([]byte, 128)
	if n, _, err := scannerRaw.ReadFrom(tmp); err == nil {
		t.Fatalf("expected 0 response bytes to scanner, got %d bytes", n)
	}
	_ = wrongCliRaw.SetReadDeadline(time.Now().Add(80 * time.Millisecond))
	if n, _, err := wrongCliRaw.ReadFrom(tmp); err == nil {
		t.Fatalf("expected 0 response bytes to wrongCli, got %d bytes", n)
	}
}

func TestDirectObfsJunkIgnored(t *testing.T) {
	srvRaw := listenLocalUDP(t)
	cliRaw := listenLocalUDP(t)
	key := testKey(0x42)

	srv, err := WrapDirectPacketConn(srvRaw, key)
	if err != nil {
		t.Fatalf("WrapDirectPacketConn srv: %v", err)
	}
	cli, err := WrapDirectPacketConn(cliRaw, key)
	if err != nil {
		t.Fatalf("WrapDirectPacketConn cli: %v", err)
	}

	if err := cli.SendHandshakeJunk(srvRaw.LocalAddr(), 3); err != nil {
		t.Fatalf("SendHandshakeJunk: %v", err)
	}
	want := []byte("real-quic-initial-after-junk")
	if _, err := cli.WriteTo(want, srvRaw.LocalAddr()); err != nil {
		t.Fatalf("WriteTo: %v", err)
	}

	_ = srv.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 2048)
	n, _, err := srv.ReadFrom(buf)
	if err != nil {
		t.Fatalf("ReadFrom: %v", err)
	}
	if !bytes.Equal(buf[:n], want) {
		t.Fatalf("got %q, want %q", buf[:n], want)
	}
	if got := srv.JunkPackets(); got != 3 {
		t.Fatalf("JunkPackets = %d, want 3", got)
	}
}

func TestRTPObfsRoundTripAndHeaderFormat(t *testing.T) {
	srvRaw := listenLocalUDP(t)
	cliRaw := listenLocalUDP(t)
	snifferRaw := listenLocalUDP(t)
	key := testKey(0x55)
	const ssrc = uint32(0x12345678)

	cli, err := WrapRTPPacketConn(cliRaw, ssrc, 111, key)
	if err != nil {
		t.Fatalf("WrapRTPPacketConn cli: %v", err)
	}
	srv, err := WrapRTPPacketConn(srvRaw, ssrc, 111, key)
	if err != nil {
		t.Fatalf("WrapRTPPacketConn srv: %v", err)
	}

	// First inspect raw wire format via sniffer.
	plaintext := []byte("QUIC-HEADER-AND-PAYLOAD-BYTES")
	if _, err := cli.WriteTo(plaintext, snifferRaw.LocalAddr()); err != nil {
		t.Fatalf("WriteTo sniffer: %v", err)
	}
	_ = snifferRaw.SetReadDeadline(time.Now().Add(2 * time.Second))
	wire := make([]byte, 2048)
	wn, _, err := snifferRaw.ReadFrom(wire)
	if err != nil {
		t.Fatalf("sniffer ReadFrom: %v", err)
	}
	if wn != 12+len(plaintext) {
		t.Fatalf("wire length = %d, want %d", wn, 12+len(plaintext))
	}
	if wire[0]>>6 != 2 {
		t.Fatalf("RTP version = %d, want 2", wire[0]>>6)
	}
	if wire[1]&0x7F != 111 {
		t.Fatalf("RTP payload type = %d, want 111", wire[1]&0x7F)
	}
	if gotSSRC := binary.BigEndian.Uint32(wire[8:12]); gotSSRC != ssrc {
		t.Fatalf("RTP SSRC = %#x, want %#x", gotSSRC, ssrc)
	}
	if bytes.Equal(wire[12:wn], plaintext) {
		t.Fatal("RTP payload was not masked on the wire")
	}

	// Verify round-trip unwrap on server.
	if _, err := cli.WriteTo(plaintext, srvRaw.LocalAddr()); err != nil {
		t.Fatalf("WriteTo srv: %v", err)
	}
	_ = srv.SetReadDeadline(time.Now().Add(2 * time.Second))
	out := make([]byte, 2048)
	n, _, err := srv.ReadFrom(out)
	if err != nil {
		t.Fatalf("srv ReadFrom: %v", err)
	}
	if !bytes.Equal(out[:n], plaintext) {
		t.Fatalf("got %q, want %q", out[:n], plaintext)
	}
}
