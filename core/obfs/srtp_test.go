package obfs

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"testing"
	"time"
)

func quicLookingPayload(size int) []byte {
	if size < 5 {
		size = 5
	}
	p := make([]byte, size)
	p[0] = 0xC0 // QUIC long header, Fixed Bit set
	binary.BigEndian.PutUint32(p[1:5], 0x00000001)
	if _, err := rand.Read(p[5:]); err != nil {
		for i := 5; i < len(p); i++ {
			p[i] = byte(i)
		}
	}
	return p
}

func TestSRTPObfsRoundTripAndHeaderFormat(t *testing.T) {
	srvRaw := listenLocalUDP(t)
	cliRaw := listenLocalUDP(t)
	snifferRaw := listenLocalUDP(t)
	key := testKey(0x5A)
	const ssrc = uint32(0x11223344)

	cli, err := WrapSRTPPacketConn(cliRaw, ssrc, SRTPModeAudio, key)
	if err != nil {
		t.Fatalf("WrapSRTPPacketConn cli: %v", err)
	}
	srv, err := WrapSRTPPacketConn(srvRaw, ssrc^0xFFFF, SRTPModeUnified, key)
	if err != nil {
		t.Fatalf("WrapSRTPPacketConn srv: %v", err)
	}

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

	if wire[0]>>6 != 2 {
		t.Fatalf("RTP version = %d, want 2", wire[0]>>6)
	}
	if wire[0]&0x20 == 0 {
		t.Fatal("P (padding) bit must be set")
	}
	if wire[0]&0x0F != 1 {
		t.Fatalf("CSRC count = %d, want 1", wire[0]&0x0F)
	}
	if pt := wire[1] & 0x7F; pt != srtpAudioPayload {
		t.Fatalf("payload type = %d, want %d", pt, srtpAudioPayload)
	}
	if got := binary.BigEndian.Uint32(wire[8:12]); got != ssrc {
		t.Fatalf("SSRC = %#x, want %#x", got, ssrc)
	}
	if binary.BigEndian.Uint32(wire[12:16]) == 0 {
		t.Fatal("CSRC nonce must be non-zero")
	}
	// Header 16 + payload + padding (2..5) + tag 10.
	if wn < srtpHeaderSize+len(plaintext)+2+srtpTagSize ||
		wn > srtpHeaderSize+len(plaintext)+5+srtpTagSize {
		t.Fatalf("wire length = %d, want %d..%d", wn,
			srtpHeaderSize+len(plaintext)+2+srtpTagSize,
			srtpHeaderSize+len(plaintext)+5+srtpTagSize)
	}
	if bytes.Contains(wire, plaintext) {
		t.Fatal("payload appears in cleartext on the wire")
	}

	// Round-trip through a differently-configured receiver.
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

	// Server replies: the client must unwrap it.
	reply := []byte("server-reply")
	if _, err := srv.WriteTo(reply, cliRaw.LocalAddr()); err != nil {
		t.Fatalf("srv WriteTo: %v", err)
	}
	_ = cli.SetReadDeadline(time.Now().Add(2 * time.Second))
	m, _, err := cli.ReadFrom(out)
	if err != nil {
		t.Fatalf("cli ReadFrom: %v", err)
	}
	if !bytes.Equal(out[:m], reply) {
		t.Fatalf("reply = %q, want %q", out[:m], reply)
	}
}

func TestSRTPModesPickPayloadTypes(t *testing.T) {
	cases := []struct {
		mode   SRTPMode
		size   int
		wantPT uint8
	}{
		{SRTPModeAudio, 1200, srtpAudioPayload},
		{SRTPModeVideo, 40, srtpVideoPayload},
		{SRTPModeUnified, 40, srtpAudioPayload},
		{SRTPModeUnified, 1200, srtpVideoPayload},
	}
	for _, tc := range cases {
		if got := tc.mode.payloadType(tc.size); got != tc.wantPT {
			t.Fatalf("%s/%d: pt = %d, want %d", tc.mode, tc.size, got, tc.wantPT)
		}
	}

	if ParseSRTPMode("") != SRTPModeUnified ||
		ParseSRTPMode("audio") != SRTPModeAudio ||
		ParseSRTPMode("video") != SRTPModeVideo ||
		ParseSRTPMode("nonsense") != SRTPModeUnified {
		t.Fatal("ParseSRTPMode mapping is wrong")
	}
	if SRTPModeAudio.String() != "audio" || SRTPModeVideo.String() != "video" || SRTPModeUnified.String() != "unified" {
		t.Fatal("SRTPMode.String is wrong")
	}
}

func TestSRTPDropsGarbageAndWrongKey(t *testing.T) {
	srvRaw := listenLocalUDP(t)
	wrongRaw := listenLocalUDP(t)
	srv, err := WrapSRTPPacketConn(srvRaw, 1, SRTPModeUnified, testKey(0x11))
	if err != nil {
		t.Fatalf("WrapSRTPPacketConn srv: %v", err)
	}

	garbage := make([]byte, 64)
	_, _ = rand.Read(garbage)
	if _, err := wrongRaw.WriteTo(garbage, srvRaw.LocalAddr()); err != nil {
		t.Fatalf("garbage WriteTo: %v", err)
	}

	wrong, err := WrapSRTPPacketConn(wrongRaw, 2, SRTPModeUnified, testKey(0x22))
	if err != nil {
		t.Fatalf("WrapSRTPPacketConn wrong: %v", err)
	}
	if _, err := wrong.WriteTo(quicLookingPayload(80), srvRaw.LocalAddr()); err != nil {
		t.Fatalf("wrong-key WriteTo: %v", err)
	}

	_ = srv.SetReadDeadline(time.Now().Add(150 * time.Millisecond))
	buf := make([]byte, 2048)
	if _, _, err := srv.ReadFrom(buf); err == nil {
		t.Fatal("expected timeout, got a packet")
	}
	if got := srv.DroppedPackets(); got < 2 {
		t.Fatalf("DroppedPackets = %d, want >= 2", got)
	}
}

func TestDualConnAcceptsSRTPAndRepliesInKind(t *testing.T) {
	srvRaw := listenLocalUDP(t)
	cliRaw := listenLocalUDP(t)
	scannerRaw := listenLocalUDP(t)
	key := testKey(0x6C)

	dual, err := WrapDualPacketConn(srvRaw, key)
	if err != nil {
		t.Fatalf("WrapDualPacketConn: %v", err)
	}
	cli, err := WrapSRTPPacketConn(cliRaw, 0xDEADBEEF, SRTPModeVideo, key)
	if err != nil {
		t.Fatalf("WrapSRTPPacketConn: %v", err)
	}

	garbage := make([]byte, 72)
	_, _ = rand.Read(garbage)
	if _, err := scannerRaw.WriteTo(garbage, srvRaw.LocalAddr()); err != nil {
		t.Fatalf("scanner WriteTo: %v", err)
	}

	payload := quicLookingPayload(300)
	if _, err := cli.WriteTo(payload, srvRaw.LocalAddr()); err != nil {
		t.Fatalf("cli WriteTo: %v", err)
	}

	_ = dual.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 2048)
	n, addr, err := dual.ReadFrom(buf)
	if err != nil {
		t.Fatalf("dual ReadFrom SRTP: %v", err)
	}
	if !bytes.Equal(buf[:n], payload) {
		t.Fatalf("payload mismatch: got %d bytes", n)
	}
	if dual.DroppedPackets() == 0 {
		t.Fatal("expected scanner packet to be dropped")
	}

	reply := quicLookingPayload(120)
	if _, err := dual.WriteTo(reply, addr); err != nil {
		t.Fatalf("dual WriteTo: %v", err)
	}
	_ = cli.SetReadDeadline(time.Now().Add(2 * time.Second))
	m, _, err := cli.ReadFrom(buf)
	if err != nil {
		t.Fatalf("cli ReadFrom reply: %v", err)
	}
	if !bytes.Equal(buf[:m], reply) {
		t.Fatalf("reply mismatch: got %d bytes", m)
	}
}
