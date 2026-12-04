package liveness

import (
	"sync"
	"time"
)

const (
	ActiveNoiseMin    = 8 * time.Second
	ActiveNoiseMax    = 14 * time.Second
	ActiveDeadTimeout = 15 * time.Second

	SleepNoiseMin    = 20 * time.Second
	SleepNoiseMax    = 30 * time.Second
	SleepDeadTimeout = 45 * time.Second

	FreezeGapThreshold = 5 * time.Second
	WakeGraceWindow    = 5 * time.Second

	ewmaAlpha = 0.25
)

// Decision describes what action a stream should take on the current planner tick.
type Decision struct {
	SendNoise bool
	Dead      bool
	Woke      bool
	SilentFor time.Duration
}

// Planner tracks bidirectional comfort-noise liveness, Android Doze freeze recovery,
// and EWMA RTT + consecutive miss scoring for a single transport stream.
type Planner struct {
	mu       sync.Mutex
	randIntn func(int) int

	lastTick      time.Time
	lastRx        time.Time
	lastNoiseBase time.Time
	nextNoise     time.Time
	wasSleeping   bool

	pendingPing       bool
	consecutiveMisses int
	hasRTT            bool
	ewmaRTTMs         float64
}

// NewPlanner creates a liveness Planner initialized at now.
func NewPlanner(now time.Time, randIntn func(int) int) *Planner {
	if randIntn == nil {
		randIntn = func(n int) int { return 0 }
	}
	p := &Planner{
		randIntn:      randIntn,
		lastTick:      now,
		lastRx:        now,
		lastNoiseBase: now,
	}
	p.nextNoise = now.Add(p.nextInterval(false))
	return p
}

func (p *Planner) nextInterval(screenOff bool) time.Duration {
	if screenOff {
		span := int((SleepNoiseMax - SleepNoiseMin) / time.Second)
		extra := 0
		if span > 0 {
			extra = p.randIntn(span + 1)
		}
		return SleepNoiseMin + time.Duration(extra)*time.Second
	}
	span := int((ActiveNoiseMax - ActiveNoiseMin) / time.Second)
	extra := 0
	if span > 0 {
		extra = p.randIntn(span + 1)
	}
	return ActiveNoiseMin + time.Duration(extra)*time.Second
}

// NoteRx records any valid packet received from the server on this stream.
func (p *Planner) NoteRx(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if now.After(p.lastRx) {
		p.lastRx = now
	}
}

// NotePong records a noise-pong response (0x03) with measured round-trip time.
func (p *Planner) NotePong(now time.Time, rtt time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if now.After(p.lastRx) {
		p.lastRx = now
	}
	p.pendingPing = false
	p.consecutiveMisses = 0

	ms := float64(rtt) / float64(time.Millisecond)
	if ms < 0 {
		ms = 0
	}
	if !p.hasRTT {
		p.ewmaRTTMs = ms
		p.hasRTT = true
	} else {
		p.ewmaRTTMs = (1-ewmaAlpha)*p.ewmaRTTMs + ewmaAlpha*ms
	}
}

// NoteSendPing records that a noise-ping (0x02) was sent.
// If the previous ping received no pong before this send, consecutiveMisses increments.
func (p *Planner) NoteSendPing(now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pendingPing {
		p.consecutiveMisses++
	}
	p.pendingPing = true
	p.lastNoiseBase = now
}

// EWMARTTMillis returns the smoothed RTT in milliseconds.
func (p *Planner) EWMARTTMillis() float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ewmaRTTMs
}

// ConsecutiveMisses returns the count of unacknowledged noise pings.
func (p *Planner) ConsecutiveMisses() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.consecutiveMisses
}

// Score computes the stream quality score (lower is better).
func (p *Planner) Score() float64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ewmaRTTMs + float64(p.consecutiveMisses)*500.0
}

// Step evaluates stream health at time now given screenOff state.
func (p *Planner) Step(now time.Time, screenOff bool) Decision {
	p.mu.Lock()
	defer p.mu.Unlock()

	timeout := ActiveDeadTimeout
	if screenOff {
		timeout = SleepDeadTimeout
	}

	tickGap := now.Sub(p.lastTick)
	p.lastTick = now

	// Transitioning into sleep mode re-schedules the next comfort-noise interval.
	if !p.wasSleeping && screenOff {
		p.nextNoise = p.lastNoiseBase.Add(p.nextInterval(true))
	}

	// Detect wake-up from Android Doze or screen turn-on.
	wokeFromSleep := p.wasSleeping && !screenOff
	freezeGap := !screenOff && tickGap > FreezeGapThreshold
	p.wasSleeping = screenOff

	if wokeFromSleep || freezeGap {
		floor := now.Add(-(timeout - WakeGraceWindow))
		if p.lastRx.Before(floor) {
			p.lastRx = floor
		}
		p.lastNoiseBase = now
		p.nextNoise = now.Add(p.nextInterval(screenOff))
		return Decision{
			SendNoise: true,
			Dead:      false,
			Woke:      true,
			SilentFor: now.Sub(p.lastRx),
		}
	}

	silent := now.Sub(p.lastRx)
	if silent > timeout {
		return Decision{
			Dead:      true,
			SilentFor: silent,
		}
	}

	sendNoise := false
	if !now.Before(p.nextNoise) {
		sendNoise = true
		p.lastNoiseBase = now
		p.nextNoise = now.Add(p.nextInterval(screenOff))
	}

	return Decision{
		SendNoise: sendNoise,
		Dead:      false,
		Woke:      false,
		SilentFor: silent,
	}
}
