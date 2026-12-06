package obfs

import (
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/chacha20"
	"golang.org/x/crypto/chacha20poly1305"
)

type peerMode uint8

const (
	peerDirect peerMode = 1
	peerRTP    peerMode = 2
	peerSRTP   peerMode = 3
)

type peerObfsState struct {
	mode     peerMode
	ssrc     uint32
	pt       uint8
	lastSeen time.Time
}

// DualConn wraps a server net.PacketConn so a single UDP port simultaneously accepts
// both Direct Stealth (AEAD) clients and TURN-relayed RTP-wrapped clients,
// while silently dropping unauthenticated scanner traffic with zero response bytes.
type DualConn struct {
	pc              net.PacketConn
	directAEAD      cipher.AEAD
	rtpKey          []byte
	srtp            *srtpCodec
	seq             atomic.Uint32
	srtpTS          atomic.Uint32
	srtpLastWrite   atomic.Int64
	receivedPackets atomic.Uint64
	droppedPackets  atomic.Uint64
	junkPackets     atomic.Uint64
	probePackets    atomic.Uint64

	peersMu sync.RWMutex
	peers   map[string]peerObfsState
}

// WrapDualPacketConn creates a DualConn around pc using a 32-byte obfsKey.
func WrapDualPacketConn(pc net.PacketConn, obfsKey []byte) (*DualConn, error) {
	if pc == nil {
		return nil, errNilPacketConn
	}
	dk, err := DeriveKey(obfsKey, "quictt/v1/direct-obfs")
	if err != nil {
		return nil, err
	}
	aead, err := chacha20poly1305.New(dk)
	if err != nil {
		return nil, fmt.Errorf("chacha20poly1305: %w", err)
	}
	rk, err := DeriveKey(obfsKey, "quictt/v1/rtp-obfs")
	if err != nil {
		return nil, err
	}
	srtp, err := newSRTPCodec(obfsKey)
	if err != nil {
		return nil, err
	}
	return &DualConn{
		pc:         pc,
		directAEAD: aead,
		rtpKey:     rk,
		srtp:       srtp,
		peers:      make(map[string]peerObfsState),
	}, nil
}

// DroppedPackets returns how many unauthenticated/garbage packets were silently discarded.
func (c *DualConn) DroppedPackets() uint64 { return c.droppedPackets.Load() }

// ReceivedPackets returns how many UDP datagrams were read from the socket,
// including unauthenticated ones. A zero value after startup means nothing
// reaches the host (firewall, wrong public IP/port or CGNAT).
func (c *DualConn) ReceivedPackets() uint64 { return c.receivedPackets.Load() }

// JunkPackets returns how many authenticated handshake junk frames were ignored.
func (c *DualConn) JunkPackets() uint64 { return c.junkPackets.Load() }

// ProbePackets returns how many authenticated stateless 0x04 path probes were echoed.
func (c *DualConn) ProbePackets() uint64 { return c.probePackets.Load() }

func (c *DualConn) setPeer(addr net.Addr, st peerObfsState) {
	if addr == nil {
		return
	}
	st.lastSeen = time.Now()
	c.peersMu.Lock()
	if len(c.peers) > 4096 {
		cutoff := st.lastSeen.Add(-5 * time.Minute)
		for k, v := range c.peers {
			if v.lastSeen.Before(cutoff) {
				delete(c.peers, k)
			}
		}
	}
	c.peers[addr.String()] = st
	c.peersMu.Unlock()
}

func (c *DualConn) getPeer(addr net.Addr) (peerObfsState, bool) {
	if addr == nil {
		return peerObfsState{}, false
	}
	c.peersMu.RLock()
	st, ok := c.peers[addr.String()]
	c.peersMu.RUnlock()
	return st, ok
}

func looksLikeQUICv1(plain []byte, knownRTP bool) bool {
	if len(plain) == 0 {
		return false
	}
	// QUIC long header (Initial/Handshake/0-RTT/Retry): Header Form = 1, Version = 0x00000001.
	if (plain[0] & 0x80) != 0 {
		return len(plain) >= 5 && binary.BigEndian.Uint32(plain[1:5]) == 0x00000001
	}
	// QUIC short header (1-RTT): only accepted for an already authenticated RTP peer, Fixed Bit = 1.
	return knownRTP && (plain[0]&0x40) != 0
}

func (c *DualConn) ReadFrom(p []byte) (int, net.Addr, error) {
	bufSize := len(p) + directNonceSize + 1 + c.directAEAD.Overhead()
	if bufSize < 2048 {
		bufSize = 2048
	}
	wire := make([]byte, bufSize)
	minDirect := directNonceSize + 1 + c.directAEAD.Overhead()

	for {
		n, addr, err := c.pc.ReadFrom(wire)
		if err != nil {
			return 0, addr, err
		}
		c.receivedPackets.Add(1)

		// 1. Try Direct AEAD first.
		if n >= minDirect {
			nonce := wire[:directNonceSize]
			if plain, openErr := c.directAEAD.Open(nil, nonce, wire[directNonceSize:n], nil); openErr == nil && len(plain) >= 1 {
				switch plain[0] {
				case directFrameJunk:
					c.junkPackets.Add(1)
					continue
				case directFrameProbeReq:
					if len(plain) >= 9 {
						c.probePackets.Add(1)
						_ = c.writeProbeEcho(plain[1:9], addr)
					}
					continue
				case directFrameData:
					c.setPeer(addr, peerObfsState{mode: peerDirect})
					payload := plain[1:]
					copied := copy(p, payload)
					if copied < len(payload) {
						return copied, addr, io.ErrShortBuffer
					}
					return copied, addr, nil
				}
			}
		}

		// 2. Try SRTP-wrapped QUIC packet. The HMAC tag is verified before any
		// plaintext is considered, so random scanners are rejected cheaply.
		if c.srtp != nil {
			if h, plain, ok := c.srtp.open(wire[:n]); ok && len(plain) > 0 {
				st, hasPeer := c.getPeer(addr)
				knownSRTP := hasPeer && st.mode == peerSRTP && st.ssrc == h.ssrc
				if looksLikeQUICv1(plain, knownSRTP) {
					c.setPeer(addr, peerObfsState{mode: peerSRTP, ssrc: h.ssrc, pt: h.pt})
					copied := copy(p, plain)
					if copied < len(plain) {
						return copied, addr, io.ErrShortBuffer
					}
					return copied, addr, nil
				}
			}
		}

		// 3. Try legacy RTP-wrapped QUIC packet.
		if n > rtpHeaderSize && (wire[0]>>6) == 2 {
			pt := wire[1] & 0x7F
			seqVal := binary.BigEndian.Uint16(wire[2:4])
			ssrc := binary.BigEndian.Uint32(wire[8:12])
			nonce := rtpNonce(ssrc, seqVal, pt)
			if stream, chErr := chacha20.NewUnauthenticatedCipher(c.rtpKey, nonce[:]); chErr == nil {
				plain := make([]byte, n-rtpHeaderSize)
				stream.XORKeyStream(plain, wire[rtpHeaderSize:n])

				st, hasPeer := c.getPeer(addr)
				knownRTP := hasPeer && st.mode == peerRTP && st.ssrc == ssrc
				if looksLikeQUICv1(plain, knownRTP) {
					c.setPeer(addr, peerObfsState{mode: peerRTP, ssrc: ssrc, pt: pt})
					copied := copy(p, plain)
					if copied < len(plain) {
						return copied, addr, io.ErrShortBuffer
					}
					return copied, addr, nil
				}
			}
		}

		// 4. Invalid / scanner traffic -> silently discard.
		c.droppedPackets.Add(1)
	}
}

func (c *DualConn) WriteTo(p []byte, addr net.Addr) (int, error) {
	if st, ok := c.getPeer(addr); ok && st.mode == peerSRTP {
		pt := st.pt
		if pt == 0 {
			pt = defaultRTPPayload
		}
		h := srtpHeader{
			ssrc: st.ssrc,
			csrc: secureRandUint32(),
			seq:  uint16(c.seq.Add(1)),
			ts:   advanceTimestamp(&c.srtpTS, &c.srtpLastWrite, pt),
			pt:   pt,
		}
		if _, err := c.pc.WriteTo(c.srtp.seal(h, p), addr); err != nil {
			return 0, err
		}
		return len(p), nil
	}

	if st, ok := c.getPeer(addr); ok && st.mode == peerRTP {
		seqVal := uint16(c.seq.Add(1))
		tsVal := uint32(seqVal) * rtpTimestampStride
		pt := st.pt
		if pt == 0 {
			pt = defaultRTPPayload
		}

		wire := make([]byte, rtpHeaderSize+len(p))
		wire[0] = 0x80
		wire[1] = pt & 0x7F
		binary.BigEndian.PutUint16(wire[2:4], seqVal)
		binary.BigEndian.PutUint32(wire[4:8], tsVal)
		binary.BigEndian.PutUint32(wire[8:12], st.ssrc)

		nonce := rtpNonce(st.ssrc, seqVal, pt)
		stream, err := chacha20.NewUnauthenticatedCipher(c.rtpKey, nonce[:])
		if err != nil {
			return 0, err
		}
		stream.XORKeyStream(wire[rtpHeaderSize:], p)
		if _, err := c.pc.WriteTo(wire, addr); err != nil {
			return 0, err
		}
		return len(p), nil
	}

	wire := make([]byte, directNonceSize+1+len(p)+c.directAEAD.Overhead())
	nonce := wire[:directNonceSize]
	if _, err := rand.Read(nonce); err != nil {
		return 0, err
	}
	plain := make([]byte, 1+len(p))
	plain[0] = directFrameData
	copy(plain[1:], p)
	c.directAEAD.Seal(wire[directNonceSize:directNonceSize], nonce, plain, nil)
	if _, err := c.pc.WriteTo(wire, addr); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (c *DualConn) writeProbeEcho(probeID []byte, addr net.Addr) error {
	if len(probeID) != 8 || addr == nil {
		return nil
	}
	// Stateless 0x05 echo: [0x05][8B probeID][16B random pad], without touching c.peers.
	plain := make([]byte, 1+8+16)
	plain[0] = directFrameProbeEcho
	copy(plain[1:9], probeID)
	_, _ = rand.Read(plain[9:])

	wire := make([]byte, directNonceSize+len(plain)+c.directAEAD.Overhead())
	nonce := wire[:directNonceSize]
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	c.directAEAD.Seal(wire[directNonceSize:directNonceSize], nonce, plain, nil)
	_, err := c.pc.WriteTo(wire, addr)
	return err
}

func (c *DualConn) Close() error                       { return c.pc.Close() }
func (c *DualConn) LocalAddr() net.Addr                { return c.pc.LocalAddr() }
func (c *DualConn) SetDeadline(t time.Time) error      { return c.pc.SetDeadline(t) }
func (c *DualConn) SetReadDeadline(t time.Time) error  { return c.pc.SetReadDeadline(t) }
func (c *DualConn) SetWriteDeadline(t time.Time) error { return c.pc.SetWriteDeadline(t) }
