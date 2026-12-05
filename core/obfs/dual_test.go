package obfs

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"testing"
	"time"
)

func TestDualConnAcceptsDirectAndRTPAndDropsGarbage(t *testing.T) {
	srvRaw := listenLocalUDP(t)
	directRaw := listenLocalUDP(t)
	rtpRaw := listenLocalUDP(t)
	scannerRaw := listenLocalUDP(t)
	key := testKey(0x77)

	dual, err := WrapDualPacketConn(srvRaw, key)
	if err != nil {
		t.Fatalf("WrapDualPacketConn: %v", err)
	}
	directCli, err := WrapDirectPacketConn(directRaw, key)
	if err != nil {
		t.Fatalf("WrapDirectPacketConn: %v", err)
	}
	rtpCli, err := WrapRTPPacketConn(rtpRaw, 0xCAFEBABE, 111, key)
	if err != nil {
		t.Fatalf("WrapRTPPacketConn: %v", err)
	}

	// 1. Scanner sends garbage -> dropped, 0 response bytes.
	garbage := make([]byte, 72)
	_, _ = rand.Read(garbage)
	if _, err := scannerRaw.WriteTo(garbage, srvRaw.LocalAddr()); err != nil {
		t.Fatalf("scanner WriteTo: %v", err)
	}

	// 2. Direct client sends payload.
	directPayload := []byte("direct-client-hello")
	if _, err := directCli.WriteTo(directPayload, srvRaw.LocalAddr()); err != nil {
		t.Fatalf("direct WriteTo: %v", err)
	}

	_ = dual.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 2048)
	n, addr1, err := dual.ReadFrom(buf)
	if err != nil {
		t.Fatalf("dual ReadFrom direct: %v", err)
	}
	if !bytes.Equal(buf[:n], directPayload) {
		t.Fatalf("direct payload mismatch: got %q", buf[:n])
	}
	if dual.DroppedPackets() < 1 {
		t.Fatalf("expected DroppedPackets >= 1, got %d", dual.DroppedPackets())
	}

	// Server replies to Direct client -> Direct client must unwrap it cleanly.
	replyDirect := []byte("server-reply-direct")
	if _, err := dual.WriteTo(replyDirect, addr1); err != nil {
		t.Fatalf("dual WriteTo direct: %v", err)
	}
	_ = directCli.SetReadDeadline(time.Now().Add(2 * time.Second))
	rn, _, err := directCli.ReadFrom(buf)
	if err != nil {
		t.Fatalf("directCli ReadFrom: %v", err)
	}
	if !bytes.Equal(buf[:rn], replyDirect) {
		t.Fatalf("directCli got %q, want %q", buf[:rn], replyDirect)
	}

	// 3. RTP client sends a QUIC v1 Initial-shaped packet (long header bit 0x80 + version 1).
	quicLong := make([]byte, 40)
	quicLong[0] = 0xC0 // long header
	binary.BigEndian.PutUint32(quicLong[1:5], 0x00000001)
	copy(quicLong[5:], []byte("quic-v1-init"))
	if _, err := rtpCli.WriteTo(quicLong, srvRaw.LocalAddr()); err != nil {
		t.Fatalf("rtp WriteTo: %v", err)
	}

	n, addr2, err := dual.ReadFrom(buf)
	if err != nil {
		t.Fatalf("dual ReadFrom rtp: %v", err)
	}
	if !bytes.Equal(buf[:n], quicLong) {
		t.Fatalf("rtp payload mismatch")
	}

	// Server replies to RTP client -> RTP client must unwrap it via RTPConn!
	replyRTP := make([]byte, 32)
	replyRTP[0] = 0x40 // QUIC short header
	copy(replyRTP[1:], []byte("server-reply-rtp"))
	if _, err := dual.WriteTo(replyRTP, addr2); err != nil {
		t.Fatalf("dual WriteTo rtp: %v", err)
	}
	_ = rtpCli.SetReadDeadline(time.Now().Add(2 * time.Second))
	rn, _, err = rtpCli.ReadFrom(buf)
	if err != nil {
		t.Fatalf("rtpCli ReadFrom: %v", err)
	}
	if !bytes.Equal(buf[:rn], replyRTP) {
		t.Fatalf("rtpCli got %q, want %q", buf[:rn], replyRTP)
	}

	// 4. Scanner received ZERO bytes back.
	_ = scannerRaw.SetReadDeadline(time.Now().Add(60 * time.Millisecond))
	if n, _, err := scannerRaw.ReadFrom(buf); err == nil {
		t.Fatalf("expected 0 response bytes to scanner, got %d", n)
	}
}

func TestDualConnStatelessPathProbeAlongsideTURN(t *testing.T) {
	srvRaw := listenLocalUDP(t)
	rtpRaw := listenLocalUDP(t)
	probeRaw := listenLocalUDP(t)
	key := testKey(0x99)

	dual, err := WrapDualPacketConn(srvRaw, key)
	if err != nil {
		t.Fatalf("WrapDualPacketConn: %v", err)
	}
	rtpCli, err := WrapRTPPacketConn(rtpRaw, 0x11223344, 111, key)
	if err != nil {
		t.Fatalf("WrapRTPPacketConn: %v", err)
	}

	// Drain server reads asynchronously just like a live server loop.
	srvErr := make(chan error, 1)
	go func() {
		buf := make([]byte, 2048)
		for {
			_, addr, err := dual.ReadFrom(buf)
			if err != nil {
				srvErr <- err
				return
			}
			// Echo back to RTP peer so we verify peer table wasn't disturbed.
			reply := make([]byte, 24)
			reply[0] = 0x40
			copy(reply[1:], []byte("rtp-still-works"))
			_, _ = dual.WriteTo(reply, addr)
		}
	}()

	// Establish an active RTP peer session on DualConn.
	quicLong := make([]byte, 32)
	quicLong[0] = 0xC0
	binary.BigEndian.PutUint32(quicLong[1:5], 0x00000001)
	if _, err := rtpCli.WriteTo(quicLong, srvRaw.LocalAddr()); err != nil {
		t.Fatalf("rtp WriteTo: %v", err)
	}
	_ = rtpCli.SetReadDeadline(time.Now().Add(2 * time.Second))
	buf := make([]byte, 2048)
	if _, _, err := rtpCli.ReadFrom(buf); err != nil {
		t.Fatalf("initial rtp ReadFrom: %v", err)
	}

	// Send stateless 0x04 direct probe from a completely separate ephemeral UDP socket.
	probeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rtt, err := ProbeDirectPath(probeCtx, probeRaw, srvRaw.LocalAddr(), key)
	if err != nil {
		t.Fatalf("ProbeDirectPath: %v", err)
	}
	if rtt > time.Second {
		t.Fatalf("unexpectedly high loopback probe RTT: %v", rtt)
	}
	if dual.ProbePackets() != 1 {
		t.Fatalf("expected ProbePackets == 1, got %d", dual.ProbePackets())
	}

	// Confirm the active RTP peer continues working undisturbed.
	if _, err := rtpCli.WriteTo(quicLong, srvRaw.LocalAddr()); err != nil {
		t.Fatalf("second rtp WriteTo: %v", err)
	}
	if _, _, err := rtpCli.ReadFrom(buf); err != nil {
		t.Fatalf("second rtp ReadFrom: %v", err)
	}

	// Probe with wrong key must time out cleanly without receiving any echo.
	wrongCtx, wrongCancel := context.WithTimeout(context.Background(), 120*time.Millisecond)
	defer wrongCancel()
	if _, err := ProbeDirectPath(wrongCtx, listenLocalUDP(t), srvRaw.LocalAddr(), testKey(0x12)); err == nil {
		t.Fatalf("expected ProbeDirectPath with wrong key to time out")
	}
	_ = srvRaw.Close()
	<-srvErr
}
