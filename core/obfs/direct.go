package obfs

import (
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/hkdf"
)

const (
	directFrameJunk      byte = 0x00
	directFrameData      byte = 0x01
	directFrameProbeReq  byte = 0x04
	directFrameProbeEcho byte = 0x05
	directNonceSize           = chacha20poly1305.NonceSize // 12 bytes
)

var (
	errInvalidKeySize = errors.New("obfs: key must be 32 bytes")
	errNilPacketConn  = errors.New("obfs: packet conn is nil")
)

// DirectConn wraps a net.PacketConn with keyed ChaCha20-Poly1305 packet obfuscation
// and active-probing resistance (unauthenticated UDP packets are silently dropped).
type DirectConn struct {
	pc             net.PacketConn
	aead           cipher.AEAD
	droppedPackets atomic.Uint64
	junkPackets    atomic.Uint64
}

// DeriveKey derives a 32-byte subkey using HKDF-SHA256.
func DeriveKey(masterKey []byte, info string) ([]byte, error) {
	if len(masterKey) != 32 {
		return nil, errInvalidKeySize
	}
	r := hkdf.New(sha256.New, masterKey, nil, []byte(info))
	out := make([]byte, 32)
	if _, err := io.ReadFull(r, out); err != nil {
		return nil, fmt.Errorf("hkdf derive: %w", err)
	}
	return out, nil
}

// WrapDirectPacketConn creates a DirectConn around pc using a 32-byte obfsKey.
func WrapDirectPacketConn(pc net.PacketConn, obfsKey []byte) (*DirectConn, error) {
	if pc == nil {
		return nil, errNilPacketConn
	}
	k, err := DeriveKey(obfsKey, "quictt/v1/direct-obfs")
	if err != nil {
		return nil, err
	}
	aead, err := chacha20poly1305.New(k)
	if err != nil {
		return nil, fmt.Errorf("chacha20poly1305: %w", err)
	}
	return &DirectConn{
		pc:   pc,
		aead: aead,
	}, nil
}

// DroppedPackets returns how many invalid/unauthenticated packets were silently discarded.
func (c *DirectConn) DroppedPackets() uint64 {
	return c.droppedPackets.Load()
}

// JunkPackets returns how many authenticated handshake junk frames were ignored.
func (c *DirectConn) JunkPackets() uint64 {
	return c.junkPackets.Load()
}

// SendHandshakeJunk sends count (default 3 if <= 0) random-length authenticated junk packets
// with small jitter delays to mask initial QUIC packet size patterns.
func (c *DirectConn) SendHandshakeJunk(addr net.Addr, count int) error {
	if count <= 0 {
		count = 3
	}
	for i := 0; i < count; i++ {
		if i > 0 {
			delayMs := 5 + secureRandInt(21) // 5..25 ms
			time.Sleep(time.Duration(delayMs) * time.Millisecond)
		}
		junkLen := 48 + secureRandInt(145) // 48..192 bytes
		junk := make([]byte, junkLen)
		if _, err := rand.Read(junk); err != nil {
			return err
		}
		if err := c.writeFrame(directFrameJunk, junk, addr); err != nil {
			return err
		}
	}
	return nil
}

func (c *DirectConn) writeFrame(frameType byte, payload []byte, addr net.Addr) error {
	wire := make([]byte, directNonceSize+1+len(payload)+c.aead.Overhead())
	nonce := wire[:directNonceSize]
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	plain := make([]byte, 1+len(payload))
	plain[0] = frameType
	copy(plain[1:], payload)

	c.aead.Seal(wire[directNonceSize:directNonceSize], nonce, plain, nil)
	_, err := c.pc.WriteTo(wire, addr)
	return err
}

func (c *DirectConn) ReadFrom(p []byte) (int, net.Addr, error) {
	bufSize := len(p) + directNonceSize + 1 + c.aead.Overhead()
	if bufSize < 2048 {
		bufSize = 2048
	}
	wire := make([]byte, bufSize)
	minWire := directNonceSize + 1 + c.aead.Overhead()

	for {
		n, addr, err := c.pc.ReadFrom(wire)
		if err != nil {
			return 0, addr, err
		}
		if n < minWire {
			c.droppedPackets.Add(1)
			continue
		}
		nonce := wire[:directNonceSize]
		plain, openErr := c.aead.Open(nil, nonce, wire[directNonceSize:n], nil)
		if openErr != nil || len(plain) < 1 {
			c.droppedPackets.Add(1)
			continue
		}
		switch plain[0] {
		case directFrameJunk, directFrameProbeEcho:
			if plain[0] == directFrameJunk {
				c.junkPackets.Add(1)
			}
			continue
		case directFrameData:
			payload := plain[1:]
			copied := copy(p, payload)
			if copied < len(payload) {
				return copied, addr, io.ErrShortBuffer
			}
			return copied, addr, nil
		default:
			c.droppedPackets.Add(1)
			continue
		}
	}
}

func (c *DirectConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	if err := c.writeFrame(directFrameData, p, addr); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *DirectConn) Close() error                       { return c.pc.Close() }
func (c *DirectConn) LocalAddr() net.Addr                { return c.pc.LocalAddr() }
func (c *DirectConn) SetDeadline(t time.Time) error      { return c.pc.SetDeadline(t) }
func (c *DirectConn) SetReadDeadline(t time.Time) error  { return c.pc.SetReadDeadline(t) }
func (c *DirectConn) SetWriteDeadline(t time.Time) error { return c.pc.SetWriteDeadline(t) }

func secureRandInt(max int) int {
	if max <= 1 {
		return 0
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(max)))
	if err != nil {
		return 0
	}
	return int(n.Int64())
}
