package transport

import (
	"errors"
	"sync"
	"time"
)

// StreamState represents the health state of a transport stream.
type StreamState string

const (
	StreamConnecting StreamState = "connecting"
	StreamHealthy    StreamState = "healthy"
	StreamDegraded   StreamState = "degraded"
	StreamDead       StreamState = "dead"
)

// StreamInfo exposes per-stream telemetry for diagnostics UIs and Web UI.
type StreamInfo struct {
	ID                int         `json:"id"`
	State             StreamState `json:"state"`
	RTTMillis         float64     `json:"rtt_ms"`
	ConsecutiveMisses int         `json:"consecutive_misses"`
	Score             float64     `json:"score"`
}

// StreamSender abstracts a single QUIC/TURN stream for Pool routing & unit testing.
type StreamSender interface {
	ID() int
	State() StreamState
	Score() float64
	RTTMillis() float64
	Misses() int
	SendIPPacket(pkt []byte) error
}

type pinnedFlow struct {
	streamID int
	lastSeen time.Time
}

var errNoHealthyStreams = errors.New("transport: no active streams available")

// Pool distributes outbound IP packets across healthy streams using 5-tuple flow pinning
// and EWMA RTT scoring, failing over immediately when a pinned stream degrades or dies.
type Pool struct {
	mu      sync.Mutex
	streams []StreamSender
	pins    map[FlowKey]pinnedFlow
	pinTTL  time.Duration
	nowFn   func() time.Time
}

// NewPool creates a StreamPool with flow-pin expiration pinTTL (default 2m if <= 0).
func NewPool(pinTTL time.Duration) *Pool {
	if pinTTL <= 0 {
		pinTTL = 2 * time.Minute
	}
	return &Pool{
		pins:   make(map[FlowKey]pinnedFlow),
		pinTTL: pinTTL,
		nowFn:  time.Now,
	}
}

// SetStreams replaces the active list of StreamSenders.
func (p *Pool) SetStreams(streams []StreamSender) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.streams = append([]StreamSender(nil), streams...)
}

// AddOrReplaceStream adds a new stream or replaces an existing slot with the same ID.
func (p *Pool) AddOrReplaceStream(s StreamSender) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, cur := range p.streams {
		if cur.ID() == s.ID() {
			p.streams[i] = s
			return
		}
	}
	p.streams = append(p.streams, s)
}

// Diagnostics returns a snapshot of all stream slots.
func (p *Pool) Diagnostics() []StreamInfo {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]StreamInfo, 0, len(p.streams))
	for _, s := range p.streams {
		out = append(out, StreamInfo{
			ID:                s.ID(),
			State:             s.State(),
			RTTMillis:         s.RTTMillis(),
			ConsecutiveMisses: s.Misses(),
			Score:             s.Score(),
		})
	}
	return out
}

// SendIPPacket routes pkt to the pinned healthy stream or fails over to the best-scored stream.
func (p *Pool) SendIPPacket(pkt []byte) error {
	s, err := p.selectForPacket(pkt)
	if err != nil {
		return err
	}
	return s.SendIPPacket(pkt)
}

func (p *Pool) selectForPacket(pkt []byte) (StreamSender, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(p.streams) == 0 {
		return nil, errNoHealthyStreams
	}

	now := p.nowFn()
	if len(p.pins) > 4096 {
		for k, v := range p.pins {
			if now.Sub(v.lastSeen) > p.pinTTL {
				delete(p.pins, k)
			}
		}
	}

	fk, hasFlow := ExtractFlowKey(pkt)
	if hasFlow {
		if pf, ok := p.pins[fk]; ok && now.Sub(pf.lastSeen) <= p.pinTTL {
			if pinned := p.findHealthyByIDLocked(pf.streamID); pinned != nil {
				pf.lastSeen = now
				p.pins[fk] = pf
				return pinned, nil
			}
		}
	}

	best := p.bestStreamLocked()
	if best == nil {
		return nil, errNoHealthyStreams
	}
	if hasFlow {
		p.pins[fk] = pinnedFlow{streamID: best.ID(), lastSeen: now}
	}
	return best, nil
}

func (p *Pool) findHealthyByIDLocked(id int) StreamSender {
	for _, s := range p.streams {
		if s.ID() == id && s.State() == StreamHealthy {
			return s
		}
	}
	return nil
}

func (p *Pool) bestStreamLocked() StreamSender {
	var bestHealthy StreamSender
	var bestDegraded StreamSender
	for _, s := range p.streams {
		switch s.State() {
		case StreamHealthy:
			if bestHealthy == nil || s.Score() < bestHealthy.Score() {
				bestHealthy = s
			}
		case StreamDegraded:
			if bestDegraded == nil || s.Score() < bestDegraded.Score() {
				bestDegraded = s
			}
		}
	}
	if bestHealthy != nil {
		return bestHealthy
	}
	return bestDegraded
}
