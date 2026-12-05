package obfs

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

// ProbeDirectPath sends a stateless AEAD-authenticated 0x04 path echo probe over rawConn
// to remoteAddr and waits for the corresponding 0x05 echo, measuring round-trip latency.
// It uses the caller-supplied rawConn (e.g., an Android VpnService-protected UDP socket).
func ProbeDirectPath(ctx context.Context, rawConn net.PacketConn, remoteAddr net.Addr, obfsKey []byte) (time.Duration, error) {
	if rawConn == nil {
		return 0, errNilPacketConn
	}
	if remoteAddr == nil {
		return 0, errors.New("obfs: remoteAddr is nil")
	}
	dk, err := DeriveKey(obfsKey, "quictt/v1/direct-obfs")
	if err != nil {
		return 0, err
	}
	aead, err := chacha20poly1305.New(dk)
	if err != nil {
		return 0, fmt.Errorf("chacha20poly1305: %w", err)
	}

	var probeID [8]byte
	if _, err := rand.Read(probeID[:]); err != nil {
		return 0, err
	}

	padLen := 16 + secureRandInt(17) // 16..32 bytes
	plain := make([]byte, 1+8+padLen)
	plain[0] = directFrameProbeReq
	copy(plain[1:9], probeID[:])
	_, _ = rand.Read(plain[9:])

	wire := make([]byte, directNonceSize+len(plain)+aead.Overhead())
	nonce := wire[:directNonceSize]
	if _, err := rand.Read(nonce); err != nil {
		return 0, err
	}
	aead.Seal(wire[directNonceSize:directNonceSize], nonce, plain, nil)

	deadline, hasDeadline := ctx.Deadline()
	if !hasDeadline {
		deadline = time.Now().Add(3 * time.Second)
	}
	_ = rawConn.SetDeadline(deadline)

	stopCh := make(chan struct{})
	defer close(stopCh)
	go func() {
		select {
		case <-ctx.Done():
			_ = rawConn.SetReadDeadline(time.Now())
		case <-stopCh:
		}
	}()

	start := time.Now()
	if _, err := rawConn.WriteTo(wire, remoteAddr); err != nil {
		return 0, fmt.Errorf("send path probe: %w", err)
	}

	minWire := directNonceSize + 9 + aead.Overhead()
	buf := make([]byte, 2048)
	for {
		n, _, err := rawConn.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
			return 0, fmt.Errorf("read path probe echo: %w", err)
		}
		if n < minWire {
			continue
		}
		respPlain, openErr := aead.Open(nil, buf[:directNonceSize], buf[directNonceSize:n], nil)
		if openErr != nil || len(respPlain) < 9 {
			continue
		}
		if respPlain[0] == directFrameProbeEcho && bytes.Equal(respPlain[1:9], probeID[:]) {
			rtt := time.Since(start)
			if rtt < 0 {
				rtt = 0
			}
			return rtt, nil
		}
	}
}

// ParseProbeID extracts the 8-byte uint64 probe ID from a valid 0x04/0x05 plain payload if present.
func ParseProbeID(payload []byte) (uint64, bool) {
	if len(payload) < 8 {
		return 0, false
	}
	return binary.BigEndian.Uint64(payload[:8]), true
}
