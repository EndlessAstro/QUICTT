package transport

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/EndlessAstro/QUICTT/core/liveness"
	"github.com/EndlessAstro/QUICTT/core/protocol"
	"github.com/quic-go/quic-go"
)

// QUICConfig returns the tuned QUIC configuration for QUICTT sessions.
func QUICConfig() *quic.Config {
	return &quic.Config{
		EnableDatagrams: true,
		// The first Initial packet must survive a 1500-byte path: 1400 leaves
		// room for the obfs/SRTP wrapper while still fitting the largest
		// datagrams the tuner asks for.
		InitialPacketSize:    1400,
		HandshakeIdleTimeout: 15 * time.Second,
		MaxIdleTimeout:       90 * time.Second,
		KeepAlivePeriod:      0, // Managed by QUICTT comfort-noise planner.
	}
}

// Session wraps an authenticated *quic.Conn with RFC 9221 datagram framing and liveness tracking.
type Session struct {
	id          int
	conn        *quic.Conn
	ownedTr     *quic.Transport
	ownedCloser io.Closer
	planner     *liveness.Planner
	authResp    protocol.AuthResponse

	stateMu sync.RWMutex
	state   StreamState

	txBytes atomic.Uint64
	rxBytes atomic.Uint64

	pendingMu   sync.Mutex
	pendingPing map[int64]time.Time
}

// DialSession connects to remoteAddr over packetConn, completes QUIC + TLS pin verification,
// performs the Stream 0 AUTH handshake, and returns a ready Session.
func DialSession(
	ctx context.Context,
	id int,
	packetConn net.PacketConn,
	ownedCloser io.Closer,
	remoteAddr net.Addr,
	tlsConf *tls.Config,
	authReq protocol.AuthRequest,
) (*Session, error) {
	tr := &quic.Transport{Conn: packetConn}
	qConn, err := tr.Dial(ctx, remoteAddr, tlsConf, QUICConfig())
	if err != nil {
		_ = tr.Close()
		if ownedCloser != nil {
			_ = ownedCloser.Close()
		}
		return nil, fmt.Errorf("quic dial: %w", err)
	}

	stream, err := qConn.OpenStreamSync(ctx)
	if err != nil {
		_ = qConn.CloseWithError(1, "open control stream")
		_ = tr.Close()
		if ownedCloser != nil {
			_ = ownedCloser.Close()
		}
		return nil, fmt.Errorf("open control stream: %w", err)
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = stream.SetDeadline(deadline)
	} else {
		_ = stream.SetDeadline(time.Now().Add(15 * time.Second))
	}

	authReq.Type = protocol.MsgTypeAuth
	authReq.ProtocolVersion = protocol.ProtocolVersion
	if err := protocol.WriteControlFrame(stream, authReq); err != nil {
		_ = stream.Close()
		_ = qConn.CloseWithError(1, "write auth")
		_ = tr.Close()
		if ownedCloser != nil {
			_ = ownedCloser.Close()
		}
		return nil, fmt.Errorf("write auth: %w", err)
	}

	var raw map[string]any
	if err := protocol.ReadControlFrame(stream, &raw); err != nil {
		_ = stream.Close()
		_ = qConn.CloseWithError(1, "read auth response")
		_ = tr.Close()
		if ownedCloser != nil {
			_ = ownedCloser.Close()
		}
		return nil, fmt.Errorf("read auth response: %w", err)
	}
	_ = stream.SetDeadline(time.Time{})

	rawBytes, _ := json.Marshal(raw)
	msgType, _ := raw["type"].(string)
	switch msgType {
	case protocol.MsgTypeAuthOK:
		var okResp protocol.AuthResponse
		if err := json.Unmarshal(rawBytes, &okResp); err != nil {
			_ = qConn.CloseWithError(1, "decode auth_ok")
			_ = tr.Close()
			if ownedCloser != nil {
				_ = ownedCloser.Close()
			}
			return nil, fmt.Errorf("decode auth_ok: %w", err)
		}
		_ = stream.Close()
		return &Session{
			id:          id,
			conn:        qConn,
			ownedTr:     tr,
			ownedCloser: ownedCloser,
			planner:     liveness.NewPlanner(time.Now(), rand.Intn),
			authResp:    okResp,
			state:       StreamHealthy,
			pendingPing: make(map[int64]time.Time),
		}, nil

	case protocol.MsgTypeDenied:
		var denied protocol.DeniedResponse
		_ = json.Unmarshal(rawBytes, &denied)
		_ = qConn.CloseWithError(2, "auth denied")
		_ = tr.Close()
		if ownedCloser != nil {
			_ = ownedCloser.Close()
		}
		return nil, fmt.Errorf("auth denied (%s): %s", denied.Code, denied.Message)

	default:
		_ = qConn.CloseWithError(1, "unexpected auth response")
		_ = tr.Close()
		if ownedCloser != nil {
			_ = ownedCloser.Close()
		}
		return nil, fmt.Errorf("unexpected control message type %q", msgType)
	}
}

func (s *Session) ID() int                           { return s.id }
func (s *Session) AuthConfig() protocol.AuthResponse { return s.authResp }
func (s *Session) Planner() *liveness.Planner        { return s.planner }
func (s *Session) RTTMillis() float64                { return s.planner.EWMARTTMillis() }
func (s *Session) Misses() int                       { return s.planner.ConsecutiveMisses() }
func (s *Session) Score() float64                    { return s.planner.Score() }
func (s *Session) TxBytes() uint64                   { return s.txBytes.Load() }
func (s *Session) RxBytes() uint64                   { return s.rxBytes.Load() }

func (s *Session) State() StreamState {
	s.stateMu.RLock()
	defer s.stateMu.RUnlock()
	return s.state
}

func (s *Session) SetState(st StreamState) {
	s.stateMu.Lock()
	s.state = st
	s.stateMu.Unlock()
}

// SendIPPacket wraps an IPv4/IPv6 packet in FrameIPPacket (0x01) and sends it as a QUIC datagram.
func (s *Session) SendIPPacket(pkt []byte) error {
	frame, err := protocol.EncodeIPPacket(pkt)
	if err != nil {
		return err
	}
	if err := s.conn.SendDatagram(frame); err != nil {
		return err
	}
	s.txBytes.Add(uint64(len(pkt)))
	return nil
}

// SendNoisePing sends a comfort-noise ping (0x02) with random length 26..66 bytes.
func (s *Session) SendNoisePing(now time.Time) error {
	txMs := now.UnixMilli()
	s.pendingMu.Lock()
	s.pendingPing[txMs] = now
	if len(s.pendingPing) > 32 {
		for k := range s.pendingPing {
			delete(s.pendingPing, k)
			break
		}
	}
	s.pendingMu.Unlock()

	padLen := 17 + rand.Intn(41) // 17..57
	dgram := protocol.EncodeNoisePing(txMs, padLen)
	if err := s.conn.SendDatagram(dgram); err != nil {
		return err
	}
	s.planner.NoteSendPing(now)
	s.txBytes.Add(uint64(len(dgram)))
	return nil
}

// SendPathProbe sends a FramePathProbe (0x04) datagram.
func (s *Session) SendPathProbe(probeID uint64) error {
	dgram := protocol.EncodePathProbe(probeID)
	return s.conn.SendDatagram(dgram)
}

// ReceiveLoop reads incoming QUIC datagrams until ctx is canceled or the connection closes.
// IP packets (0x01) are forwarded to onIP; NoisePong (0x03) updates the liveness planner.
func (s *Session) ReceiveLoop(ctx context.Context, onIP func([]byte)) error {
	for {
		dgram, err := s.conn.ReceiveDatagram(ctx)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				return nil
			}
			s.SetState(StreamDead)
			return err
		}
		now := time.Now()
		s.rxBytes.Add(uint64(len(dgram)))

		ft, payload, decErr := protocol.DecodeDatagram(dgram)
		if decErr != nil {
			continue
		}
		switch ft {
		case protocol.FrameIPPacket:
			s.planner.NoteRx(now)
			if s.State() == StreamDegraded && s.planner.ConsecutiveMisses() == 0 {
				s.SetState(StreamHealthy)
			}
			if onIP != nil {
				pkt := make([]byte, len(payload))
				copy(pkt, payload)
				onIP(pkt)
			}
		case protocol.FrameNoisePong:
			echoTs, tsErr := protocol.ParseNoiseTimestamp(payload)
			if tsErr != nil {
				s.planner.NoteRx(now)
				continue
			}
			rtt := 10 * time.Millisecond
			s.pendingMu.Lock()
			if sentAt, ok := s.pendingPing[echoTs]; ok {
				rtt = now.Sub(sentAt)
				delete(s.pendingPing, echoTs)
			}
			s.pendingMu.Unlock()
			s.planner.NotePong(now, rtt)
			if s.State() == StreamDegraded {
				s.SetState(StreamHealthy)
			}
		case protocol.FrameNoisePing:
			// Respond with NoisePong if received on client or peer side.
			if echoTs, tsErr := protocol.ParseNoiseTimestamp(payload); tsErr == nil {
				pong := protocol.EncodeNoisePong(echoTs, 17+rand.Intn(21))
				_ = s.conn.SendDatagram(pong)
			}
			s.planner.NoteRx(now)
		}
	}
}

// TickLiveness advances the liveness planner by one step, sending noise or marking dead/degraded.
func (s *Session) TickLiveness(now time.Time, screenOff bool) liveness.Decision {
	dec := s.planner.Step(now, screenOff)
	if dec.Dead {
		s.SetState(StreamDead)
		return dec
	}
	if dec.SendNoise {
		if err := s.SendNoisePing(now); err != nil {
			s.SetState(StreamDegraded)
		}
	}
	if s.planner.ConsecutiveMisses() >= 2 && s.State() == StreamHealthy {
		s.SetState(StreamDegraded)
	}
	return dec
}

// Close shuts down the QUIC connection and underlying transport/relay cleanly.
func (s *Session) Close() error {
	s.SetState(StreamDead)
	var firstErr error
	if s.conn != nil {
		if err := s.conn.CloseWithError(0, "session closed"); err != nil {
			firstErr = err
		}
	}
	if s.ownedTr != nil {
		if err := s.ownedTr.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if s.ownedCloser != nil {
		if err := s.ownedCloser.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
