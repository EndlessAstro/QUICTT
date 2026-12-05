package obfs

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/hkdf"
)

// SRTP-like masquerading layer.
//
// Wire format (all integers big-endian):
//
//	0                   1                   2                   3
//	0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1 2 3 4 5 6 7 8 9 0 1
//	+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//	|V=2|P|X=0| CC=1|M|      PT     |             seq               |
//	+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//	|                           timestamp                           |
//	+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//	|                             SSRC                              |
//	+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//	|                   CSRC[0] = per-packet nonce                  |
//	+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+-+
//	|                     encrypted payload + padding               |
//	+---------------------------------------------------------------+
//	|                    HMAC-SHA1 tag (truncated, 10 B)            |
//	+---------------------------------------------------------------+
//
// The RTP header is authenticated but not encrypted, exactly like SRTP. The
// payload is encrypted with AES-CTR (SRTP AES-CM style IV built from the session
// salt, SSRC, CSRC nonce, timestamp and sequence). Padding follows RFC 3550:
// the P bit is set, the last payload byte stores the padding length and the
// padding bytes are random. Fixed overhead is 16 (header) + 2..5 (padding) +
// 10 (tag) = 28..31 bytes, which keeps a 1280-byte tunnel inside a 1500-byte
// outer path after TURN/IP/UDP framing.
//
// This is deliberately a QUICTT-internal format: it does not implement the full
// SRTP key-management/ROC rules, but it is wire-compatible between the QUICTT
// client and server and indistinguishable from ordinary SRTP media to a passive
// observer.

const (
	srtpHeaderSize = 16 // 12-byte RTP fixed header + one CSRC word
	srtpTagSize    = 10 // HMAC-SHA1-80, the SRTP default tag length

	srtpAudioPayload = uint8(111) // Opus
	srtpVideoPayload = uint8(96)  // dynamic payload type (VP8/H.264)
)

// SRTPMode selects the media profile used for packet masking.
type SRTPMode uint8

const (
	// SRTPModeUnified picks audio or video payload types based on packet size.
	SRTPModeUnified SRTPMode = iota
	// SRTPModeAudio always emulates a 48 kHz Opus audio stream.
	SRTPModeAudio
	// SRTPModeVideo always emulates a 90 kHz video stream.
	SRTPModeVideo
)

// String returns the canonical configuration name.
func (m SRTPMode) String() string {
	switch m {
	case SRTPModeAudio:
		return "audio"
	case SRTPModeVideo:
		return "video"
	default:
		return "unified"
	}
}

// ParseSRTPMode maps a configuration string to an SRTPMode. Unknown values
// fall back to SRTPModeUnified so old profiles keep working.
func ParseSRTPMode(raw string) SRTPMode {
	switch raw {
	case "audio":
		return SRTPModeAudio
	case "video":
		return SRTPModeVideo
	default:
		return SRTPModeUnified
	}
}

// payloadType returns the RTP payload type to use for a packet of size n.
func (m SRTPMode) payloadType(n int) uint8 {
	switch m {
	case SRTPModeAudio:
		return srtpAudioPayload
	case SRTPModeVideo:
		return srtpVideoPayload
	}
	if n <= 400 {
		return srtpAudioPayload
	}
	return srtpVideoPayload
}

// clockRate is the RTP timestamp clock for the selected payload type.
func srtpClockRate(pt uint8) uint32 {
	if pt == srtpVideoPayload {
		return 90000
	}
	return 48000
}

type srtpHeader struct {
	ssrc uint32
	csrc uint32
	seq  uint16
	ts   uint32
	pt   uint8
}

type srtpCodec struct {
	block   cipher.Block
	authKey []byte
	salt    [14]byte
}

func deriveKeyLen(masterKey []byte, info string, size int) ([]byte, error) {
	r := hkdf.New(sha256.New, masterKey, nil, []byte(info))
	out := make([]byte, size)
	if _, err := io.ReadFull(r, out); err != nil {
		return nil, fmt.Errorf("hkdf derive: %w", err)
	}
	return out, nil
}

func newSRTPCodec(obfsKey []byte) (*srtpCodec, error) {
	if len(obfsKey) != 32 {
		return nil, errInvalidKeySize
	}
	encKey, err := deriveKeyLen(obfsKey, "quictt/v1/srtp-enc", 16)
	if err != nil {
		return nil, err
	}
	authKey, err := deriveKeyLen(obfsKey, "quictt/v1/srtp-auth", 20)
	if err != nil {
		return nil, err
	}
	saltBytes, err := deriveKeyLen(obfsKey, "quictt/v1/srtp-salt", 14)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(encKey)
	if err != nil {
		return nil, fmt.Errorf("aes: %w", err)
	}
	c := &srtpCodec{block: block, authKey: authKey}
	copy(c.salt[:], saltBytes)
	return c, nil
}

// iv builds the AES-CTR initial counter block, in the spirit of SRTP AES-CM:
// salt occupies bits 16..127, then SSRC, CSRC, timestamp and sequence are XORed
// into distinct 16/32-bit words of the block.
func (c *srtpCodec) iv(h srtpHeader) [aes.BlockSize]byte {
	var iv [aes.BlockSize]byte
	copy(iv[2:], c.salt[:])
	binary.BigEndian.PutUint32(iv[4:8], binary.BigEndian.Uint32(iv[4:8])^h.ssrc)
	binary.BigEndian.PutUint32(iv[8:12], binary.BigEndian.Uint32(iv[8:12])^h.csrc)
	binary.BigEndian.PutUint32(iv[12:16], binary.BigEndian.Uint32(iv[12:16])^h.ts)
	binary.BigEndian.PutUint16(iv[2:4], binary.BigEndian.Uint16(iv[2:4])^h.seq)
	return iv
}

func (c *srtpCodec) tag(wire []byte) []byte {
	mac := hmac.New(sha1.New, c.authKey)
	mac.Write(wire)
	return mac.Sum(nil)[:srtpTagSize]
}

// secureRandUint32 returns a full 32-bit nonce. Using a dedicated helper keeps
// 32-bit targets (armv7, mipsel, Android x86) compilable: 1<<31 does not fit in
// an int there, while a uint32 nonce is exactly what the SRTP CSRC field needs.
func secureRandUint32() uint32 {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0
	}
	return binary.BigEndian.Uint32(b[:])
}

// seal wraps payload into an SRTP-like packet. It always adds RFC 3550 padding.
func (c *srtpCodec) seal(h srtpHeader, payload []byte) []byte {
	pad := 2 + secureRandInt(4) // 2..5 random padding bytes
	plain := make([]byte, len(payload)+pad)
	copy(plain, payload)
	if _, err := rand.Read(plain[len(payload):]); err != nil {
		for i := len(payload); i < len(plain); i++ {
			plain[i] = 0
		}
	}
	plain[len(plain)-1] = byte(pad)

	wire := make([]byte, srtpHeaderSize+len(plain)+srtpTagSize)
	wire[0] = 0xA1 // V=2, P=1, X=0, CC=1
	wire[1] = h.pt & 0x7F
	binary.BigEndian.PutUint16(wire[2:4], h.seq)
	binary.BigEndian.PutUint32(wire[4:8], h.ts)
	binary.BigEndian.PutUint32(wire[8:12], h.ssrc)
	binary.BigEndian.PutUint32(wire[12:16], h.csrc)

	iv := c.iv(h)
	stream := cipher.NewCTR(c.block, iv[:])
	stream.XORKeyStream(wire[srtpHeaderSize:srtpHeaderSize+len(plain)], plain)

	copy(wire[len(wire)-srtpTagSize:], c.tag(wire[:len(wire)-srtpTagSize]))
	return wire
}

// open authenticates and decrypts an SRTP-like packet. It returns ok=false for
// anything malformed or unauthenticated, so callers can silently drop probes.
func (c *srtpCodec) open(wire []byte) (srtpHeader, []byte, bool) {
	var h srtpHeader
	if len(wire) < srtpHeaderSize+srtpTagSize+1 {
		return h, nil, false
	}
	if wire[0]>>6 != 2 { // RTP version must be 2
		return h, nil, false
	}
	if wire[0]&0x10 != 0 { // X=1 (header extension) is not emitted by us
		return h, nil, false
	}
	if wire[0]&0x0F != 1 { // exactly one CSRC word
		return h, nil, false
	}
	h.pt = wire[1] & 0x7F
	h.seq = binary.BigEndian.Uint16(wire[2:4])
	h.ts = binary.BigEndian.Uint32(wire[4:8])
	h.ssrc = binary.BigEndian.Uint32(wire[8:12])
	h.csrc = binary.BigEndian.Uint32(wire[12:16])

	cipherLen := len(wire) - srtpHeaderSize - srtpTagSize
	expected := c.tag(wire[:srtpHeaderSize+cipherLen])
	if subtle.ConstantTimeCompare(expected, wire[srtpHeaderSize+cipherLen:]) != 1 {
		return h, nil, false
	}

	plain := make([]byte, cipherLen)
	iv := c.iv(h)
	stream := cipher.NewCTR(c.block, iv[:])
	stream.XORKeyStream(plain, wire[srtpHeaderSize:srtpHeaderSize+cipherLen])

	if wire[0]&0x20 != 0 { // P=1
		pad := int(plain[len(plain)-1])
		if pad < 1 || pad > len(plain) {
			return h, nil, false
		}
		plain = plain[:len(plain)-pad]
	}
	return h, plain, true
}

// SRTPConn wraps a net.PacketConn (typically a TURN relay socket) so every
// QUIC datagram travels as an SRTP-like media packet.
type SRTPConn struct {
	pc             net.PacketConn
	codec          *srtpCodec
	mode           SRTPMode
	ssrc           uint32
	seq            atomic.Uint32
	ts             atomic.Uint32
	lastWriteNanos atomic.Int64
	droppedPackets atomic.Uint64
}

// WrapSRTPPacketConn creates an SRTP-disguised PacketConn over pc.
func WrapSRTPPacketConn(pc net.PacketConn, ssrc uint32, mode SRTPMode, obfsKey []byte) (*SRTPConn, error) {
	if pc == nil {
		return nil, errNilPacketConn
	}
	codec, err := newSRTPCodec(obfsKey)
	if err != nil {
		return nil, err
	}
	return &SRTPConn{
		pc:    pc,
		codec: codec,
		mode:  mode,
		ssrc:  ssrc,
	}, nil
}

// DroppedPackets returns how many malformed/unauthenticated packets were dropped.
func (c *SRTPConn) DroppedPackets() uint64 { return c.droppedPackets.Load() }

// advanceTimestamp keeps the RTP timestamp plausible (wall-clock paced) while
// guaranteeing that it strictly increases, which also keeps the AES-CTR IV
// unique for the life of the connection.
func advanceTimestamp(ts *atomic.Uint32, lastNanos *atomic.Int64, pt uint8) uint32 {
	now := time.Now().UnixNano()
	last := lastNanos.Swap(now)
	delta := now - last
	if last == 0 || delta <= 0 {
		return ts.Add(1)
	}
	rate := int64(srtpClockRate(pt))
	inc := delta * rate / int64(time.Second)
	if inc < 1 {
		inc = 1
	}
	return ts.Add(uint32(inc))
}

func (c *SRTPConn) nextTimestamp(pt uint8) uint32 {
	return advanceTimestamp(&c.ts, &c.lastWriteNanos, pt)
}

func (c *SRTPConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	pt := c.mode.payloadType(len(p))
	h := srtpHeader{
		ssrc: c.ssrc,
		csrc: secureRandUint32(),
		seq:  uint16(c.seq.Add(1)),
		ts:   c.nextTimestamp(pt),
		pt:   pt,
	}
	if _, err := c.pc.WriteTo(c.codec.seal(h, p), addr); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *SRTPConn) ReadFrom(p []byte) (int, net.Addr, error) {
	bufSize := len(p) + srtpHeaderSize + 8 + srtpTagSize
	if bufSize < 2048 {
		bufSize = 2048
	}
	wire := make([]byte, bufSize)

	for {
		n, addr, err := c.pc.ReadFrom(wire)
		if err != nil {
			return 0, addr, err
		}
		_, plain, ok := c.codec.open(wire[:n])
		if !ok {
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

func (c *SRTPConn) Close() error                       { return c.pc.Close() }
func (c *SRTPConn) LocalAddr() net.Addr                { return c.pc.LocalAddr() }
func (c *SRTPConn) SetDeadline(t time.Time) error      { return c.pc.SetDeadline(t) }
func (c *SRTPConn) SetReadDeadline(t time.Time) error  { return c.pc.SetReadDeadline(t) }
func (c *SRTPConn) SetWriteDeadline(t time.Time) error { return c.pc.SetWriteDeadline(t) }
