package core

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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
