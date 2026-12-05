package core

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/EndlessAstro/QUICTT/core/obfs"
	"github.com/EndlessAstro/QUICTT/core/protocol"
	"github.com/EndlessAstro/QUICTT/core/transport"
)

// TestStreamsDialInParallel guards the connect path against a regression where
// streams were dialed one after another. With sequential dialing a single slow
// TURN relay consumed the whole connect budget and cancelled the remaining
// streams with a misleading "context canceled" error.
func TestStreamsDialInParallel(t *testing.T) {
	const streamCount = 6

	var arrived atomic.Int32
	allArrived := make(chan struct{})
	var once sync.Once

	dial := func(ctx context.Context, streamID int, _ transport.Mode, _ *net.UDPAddr, _ []byte) (net.PacketConn, io.Closer, error) {
		if arrived.Add(1) == streamCount {
			once.Do(func() { close(allArrived) })
		}
		select {
		case <-allArrived:
			return nil, nil, errors.New("parallel-ok")
		case <-time.After(2 * time.Second):
			return nil, nil, errors.New("streams were dialed sequentially")
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		}
	}

	eng, err := NewClientEngine(EngineConfig{
		Profile: protocol.Profile{
			V:           1,
			Name:        "Parallel Test",
			Host:        "127.0.0.1",
			Port:        56000,
			Token:       "parallel-token",
			ObfsKey:     strings.Repeat("ab", 32),
			CertPin:     strings.Repeat("cd", 32),
			Mode:        "turn",
			MTU:         1280,
			TurnStreams: streamCount,
		},
		DeviceID:     "test-parallel-device",
		DialStreamFn: dial,
	})
	if err != nil {
		t.Fatalf("NewClientEngine: %v", err)
	}
	defer func() { _ = eng.Stop() }()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	start := time.Now()
	startErr := eng.Start(ctx)
	elapsed := time.Since(start)

	if startErr == nil {
		t.Fatal("expected Start to fail because every stream dial returns an error")
	}
	if strings.Contains(startErr.Error(), "sequentially") {
		t.Fatalf("streams were not dialed in parallel: %v", startErr)
	}
	if arrived.Load() != streamCount {
		t.Fatalf("expected %d dial attempts, got %d", streamCount, arrived.Load())
	}
	if elapsed > 3*time.Second {
		t.Fatalf("parallel dialing took too long: %v", elapsed)
	}
}

// TestTURNSRTPThroughRelayConnects reproduces the client path used for TURN:
// the QUIC packets are SRTP-masked and travel through a UDP relay to a server
// whose DualConn must auto-detect the SRTP format. If the server silently drops
// those packets, the client only sees "quic dial: timeout: no recent network
// activity" after a successful allocation.
func TestTURNSRTPThroughRelayConnects(t *testing.T) {
	obfsKey := make([]byte, 32)
	for i := range obfsKey {
		obfsKey[i] = byte(i + 1)
	}
	const token = "e2e-turn-srtp-token"

	srvAddr, _, pin := startDualEchoServer(t, obfsKey, token)
	relay := startUDPRelayForwarder(t, srvAddr)

	received := make(chan []byte, 8)
	eng, err := NewClientEngine(EngineConfig{
		Profile: protocol.Profile{
			V:           1,
			Name:        "TURN SRTP Test",
			Host:        "127.0.0.1",
			Port:        srvAddr.Port,
			Token:       token,
			ObfsKey:     hex.EncodeToString(obfsKey),
			CertPin:     pin,
			Mode:        "turn",
			MTU:         1280,
			TurnStreams: 1,
		},
		DeviceID:   "test-turn-srtp",
		OnDownlink: func(pkt []byte) { received <- pkt },
		DialStreamFn: func(ctx context.Context, streamID int, mode transport.Mode, _ *net.UDPAddr, key []byte) (net.PacketConn, io.Closer, error) {
			raw, err := net.ListenPacket("udp4", "127.0.0.1:0")
			if err != nil {
				return nil, nil, err
			}
			// Emulate the TURN relay: every write goes to the relay address.
			pc := &fixedTargetPacketConn{PacketConn: raw, target: relay.Addr()}
			srtp, err := obfs.WrapSRTPPacketConn(pc, randomUint32(), obfs.SRTPModeUnified, key)
			if err != nil {
				_ = raw.Close()
				return nil, nil, err
			}
			return srtp, raw, nil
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

	want := make([]byte, 20)
	want[0] = 0x45 // IPv4, IHL=5
	want[2] = 0x00
	want[3] = 0x14 // total length = 20
	want[8] = 64   // TTL
	want[9] = 17   // UDP
	copy(want[12:16], []byte{10, 0, 0, 1})
	copy(want[16:20], []byte{10, 0, 0, 2})
	if err := eng.SendUplink(want); err != nil {
		t.Fatalf("SendUplink: %v", err)
	}
	select {
	case got := <-received:
		if len(got) == 0 {
			t.Fatal("received empty downlink packet")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no downlink through SRTP-masked TURN relay; server likely dropped SRTP packets")
	}
}
