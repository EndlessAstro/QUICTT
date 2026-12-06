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
	packets  int
}

var errNoHealthyStreams = errors.New("transport: no active streams available")

// Spray tuning, mirroring the qWDTT dispatcher: small flows stick to one relay
// (so TCP handshakes and request/response round trips never get reordered),
// while bulk traffic is spread packet-by-packet across every healthy relay.
const (
	// sprayFlowBudget is how many packets a fresh flow may send before it is
	// demoted to sticky flow pinning. Below it the flow is still in its
	// handshake/ramp-up phase where reordering on a relay change is harmful.
	sprayFlowBudget = 64
	// sprayPriorityBytes marks small, latency-sensitive packets (pure TCP ACKs,
	// DNS). They always go to the current best-scored relay because reordering
	// them costs more than the extra throughput spray would give.
	sprayPriorityBytes = 128
	// sprayMaxPins bounds the flow table. Once exceeded, expired pins are
	// dropped first and the rest of the table is reset rather than grown.
	sprayMaxPins = 16384
)

// Pool distributes outbound IP packets across healthy streams.
//
// Small flows keep 5-tuple flow pinning with EWMA RTT scoring and fail over
// immediately when the pinned stream degrades or dies. Bulk flows are sprayed
// round-robin across every healthy stream: a single TURN relay caps out far
// below the link speed, so one flow per stream (the old behaviour) wasted most
// of the pool.
type Pool struct {
	mu       sync.Mutex
	streams  []StreamSender
	pins     map[FlowKey]pinnedFlow
	pinTTL   time.Duration
	nowFn    func() time.Time
	sprayIdx int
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
	if len(p.pins) > sprayMaxPins {
		p.prunePinsLocked(now)
	}

	fk, hasFlow := ExtractFlowKey(pkt)
	var pin pinnedFlow
	var hasPin bool
	if hasFlow {
		pin, hasPin = p.pins[fk]
		if hasPin && now.Sub(pin.lastSeen) > p.pinTTL {
			hasPin = false
		}
	}

	// Latency-sensitive small packets and flows still in their handshake or
	// ramp-up phase keep the old sticky behaviour.
	if !hasFlow || len(pkt) <= sprayPriorityBytes || (hasPin && pin.packets < sprayFlowBudget) {
		s := p.pinnedOrBestLocked(pin, hasPin)
		if s == nil {
			return nil, errNoHealthyStreams
		}
		if hasFlow {
			p.setPinLocked(fk, pin, hasPin, s.ID(), now)
		}
		return s, nil
	}

	// Bulk traffic: spray across every healthy stream so no single relay
	// becomes the bottleneck. Downlink traffic follows the same streams in
	// reverse, so one slow relay only costs its 1/N share.
	s := p.nextHealthyLocked()
	if s == nil {
		s = p.bestStreamLocked()
	}
	if s == nil {
		return nil, errNoHealthyStreams
	}
	p.setPinLocked(fk, pin, hasPin, s.ID(), now)
	return s, nil
}

// setPinLocked records the stream chosen for a flow and bumps its packet budget.
func (p *Pool) setPinLocked(fk FlowKey, pin pinnedFlow, hasPin bool, streamID int, now time.Time) {
	if hasPin {
		pin.streamID = streamID
		pin.packets++
	} else {
		pin = pinnedFlow{streamID: streamID, packets: 1}
	}
	pin.lastSeen = now
	p.pins[fk] = pin
}

// pinnedOrBestLocked returns the healthy stream a flow is pinned to, falling
// back to the best-scored stream (and re-pinning happens in the caller).
func (p *Pool) pinnedOrBestLocked(pin pinnedFlow, hasPin bool) StreamSender {
	if hasPin {
		if pinned := p.findHealthyByIDLocked(pin.streamID); pinned != nil {
			return pinned
		}
	}
	return p.bestStreamLocked()
}

// prunePinsLocked drops expired pins, then resets the table if it is still
// oversized. The flow table is a routing hint, so losing entries is harmless.
func (p *Pool) prunePinsLocked(now time.Time) {
	for k, v := range p.pins {
		if now.Sub(v.lastSeen) > p.pinTTL {
			delete(p.pins, k)
		}
	}
	if len(p.pins) > sprayMaxPins {
		p.pins = make(map[FlowKey]pinnedFlow)
	}
}

// nextHealthyLocked returns the next healthy stream in round-robin order.
func (p *Pool) nextHealthyLocked() StreamSender {
	n := len(p.streams)
	for i := 0; i < n; i++ {
		idx := (p.sprayIdx + i) % n
		if p.streams[idx].State() == StreamHealthy {
			p.sprayIdx = (idx + 1) % n
			return p.streams[idx]
		}
	}
	return nil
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
