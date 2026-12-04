package obfs

import (
	"encoding/binary"
	"io"
	"net"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/chacha20"
)

const (
	rtpHeaderSize      = 12
	defaultRTPPayload  = uint8(111) // Opus audio payload type
	rtpTimestampStride = uint32(960)
)

// RTPConn wraps a net.PacketConn (typically a TURN relay socket) with a 12-byte RTP header
// and a lightweight ChaCha20 stream mask keyed by obfsKey + SSRC + Seq.
type RTPConn struct {
	pc             net.PacketConn
	key            []byte
	ssrc           uint32
	payloadType    uint8
	seq            atomic.Uint32
	droppedPackets atomic.Uint64
}

// WrapRTPPacketConn creates an RTP-disguised PacketConn over pc.
// If pt == 0, defaults to 111 (Opus). obfsKey must be 32 bytes.
func WrapRTPPacketConn(pc net.PacketConn, ssrc uint32, pt uint8, obfsKey []byte) (*RTPConn, error) {
	if pc == nil {
		return nil, errNilPacketConn
	}
	k, err := DeriveKey(obfsKey, "quictt/v1/rtp-obfs")
	if err != nil {
		return nil, err
	}
	if pt == 0 {
		pt = defaultRTPPayload
	}
	return &RTPConn{
		pc:          pc,
		key:         k,
		ssrc:        ssrc,
		payloadType: pt & 0x7F,
	}, nil
}

// DroppedPackets returns how many malformed/non-RTP packets were discarded.
func (c *RTPConn) DroppedPackets() uint64 {
	return c.droppedPackets.Load()
}

func rtpNonce(ssrc uint32, seq uint16, pt uint8) [chacha20.NonceSize]byte {
	var nonce [chacha20.NonceSize]byte
	binary.BigEndian.PutUint32(nonce[4:8], ssrc)
	binary.BigEndian.PutUint16(nonce[8:10], seq)
	nonce[10] = pt
	return nonce
}

func (c *RTPConn) xorPayload(dst, src []byte, ssrc uint32, seq uint16, pt uint8) error {
	nonce := rtpNonce(ssrc, seq, pt)
	cipherStream, err := chacha20.NewUnauthenticatedCipher(c.key, nonce[:])
	if err != nil {
		return err
	}
	cipherStream.XORKeyStream(dst, src)
	return nil
}

func (c *RTPConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	seqVal := uint16(c.seq.Add(1))
	tsVal := uint32(seqVal) * rtpTimestampStride

	wire := make([]byte, rtpHeaderSize+len(p))
	wire[0] = 0x80 // V=2, P=0, X=0, CC=0
	wire[1] = c.payloadType
	binary.BigEndian.PutUint16(wire[2:4], seqVal)
	binary.BigEndian.PutUint32(wire[4:8], tsVal)
	binary.BigEndian.PutUint32(wire[8:12], c.ssrc)

	if err := c.xorPayload(wire[rtpHeaderSize:], p, c.ssrc, seqVal, c.payloadType); err != nil {
		return 0, err
	}
	if _, err := c.pc.WriteTo(wire, addr); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *RTPConn) ReadFrom(p []byte) (int, net.Addr, error) {
	bufSize := len(p) + rtpHeaderSize
	if bufSize < 2048 {
		bufSize = 2048
	}
	wire := make([]byte, bufSize)

	for {
		n, addr, err := c.pc.ReadFrom(wire)
		if err != nil {
			return 0, addr, err
		}
		if n <= rtpHeaderSize || (wire[0]>>6) != 2 {
			c.droppedPackets.Add(1)
			continue
		}
		pt := wire[1] & 0x7F
		seqVal := binary.BigEndian.Uint16(wire[2:4])
		ssrc := binary.BigEndian.Uint32(wire[8:12])
		payloadLen := n - rtpHeaderSize

		plain := make([]byte, payloadLen)
		if err := c.xorPayload(plain, wire[rtpHeaderSize:n], ssrc, seqVal, pt); err != nil {
			c.droppedPackets.Add(1)
			continue
		}
		copied := copy(p, plain)
		if copied < len(plain) {
			return copied, addr, io.ErrShortBuffer
		}
		return copied, addr, nil
	}
}

func (c *RTPConn) Close() error                       { return c.pc.Close() }
func (c *RTPConn) LocalAddr() net.Addr                { return c.pc.LocalAddr() }
func (c *RTPConn) SetDeadline(t time.Time) error      { return c.pc.SetDeadline(t) }
func (c *RTPConn) SetReadDeadline(t time.Time) error  { return c.pc.SetReadDeadline(t) }
func (c *RTPConn) SetWriteDeadline(t time.Time) error { return c.pc.SetWriteDeadline(t) }
