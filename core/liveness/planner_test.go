package liveness

import (
	"testing"
	"time"
)

func deterministicRand(val int) func(int) int {
	return func(max int) int {
		if max <= 0 {
			return 0
		}
		return val % max
	}
}

func TestLivenessActiveIntervalsAndTimeout(t *testing.T) {
	t0 := time.Unix(1700000000, 0)
	// randIntn returns 0 -> active interval = 8s (ActiveNoiseMin).
	p := NewPlanner(t0, deterministicRand(0))

	// Normal 1s ticks up to +7s: no noise needed, not dead.
	for sec := 1; sec <= 7; sec++ {
		d := p.Step(t0.Add(time.Duration(sec)*time.Second), false)
		if d.SendNoise || d.Dead || d.Woke {
			t.Fatalf("at +%ds expected quiet/alive, got %+v", sec, d)
		}
	}

	// At +8s: should send comfort-noise ping, still alive.
	d := p.Step(t0.Add(8*time.Second), false)
	if !d.SendNoise || d.Dead {
		t.Fatalf("at +8s expected SendNoise=true Dead=false, got %+v", d)
	}
	p.NoteSendPing(t0.Add(8 * time.Second))

	// Simulate ticks up to +16s with NO response from server -> must become Dead (>15s).
	for sec := 9; sec <= 15; sec++ {
		d = p.Step(t0.Add(time.Duration(sec)*time.Second), false)
		if d.Dead {
			t.Fatalf("at +%ds should not be dead yet (>15s required)", sec)
		}
	}
	d = p.Step(t0.Add(16*time.Second), false)
	if !d.Dead {
		t.Fatalf("at +16s expected Dead=true, got %+v", d)
	}
}

func TestLivenessSleepModeIntervals(t *testing.T) {
	t0 := time.Unix(1700000000, 0)
	// Sleep interval min = 20s, max = 30s. With max-half rand, choose 0 -> 20s.
	p := NewPlanner(t0, deterministicRand(0))

	// Transition immediately to sleep.
	d := p.Step(t0.Add(15*time.Second), true)
	if d.SendNoise || d.Dead {
		t.Fatalf("at +15s sleep expected quiet/alive, got %+v", d)
	}

	// At +20s sleep -> should send comfort noise.
	d = p.Step(t0.Add(20*time.Second), true)
	if !d.SendNoise || d.Dead {
		t.Fatalf("at +20s sleep expected SendNoise=true Dead=false, got %+v", d)
	}

	// Still alive at +44s without rx during sleep (<45s).
	for sec := 21; sec <= 45; sec++ {
		d = p.Step(t0.Add(time.Duration(sec)*time.Second), true)
		if d.Dead {
			t.Fatalf("sleep mode died early at +%ds", sec)
		}
	}
	// Dies at +46s.
	d = p.Step(t0.Add(46*time.Second), true)
	if !d.Dead {
		t.Fatalf("expected Dead=true at +46s in sleep mode, got %+v", d)
	}
}

func TestLivenessAndroidDozeFreezeGapDoesNotFalseKill(t *testing.T) {
	t0 := time.Unix(1700000000, 0)
	p := NewPlanner(t0, deterministicRand(0))

	// Tick at +1s.
	_ = p.Step(t0.Add(1*time.Second), false)

	// Device enters Doze for 120s! Clock jumps directly from +1s to +121s.
	wakeTime := t0.Add(121 * time.Second)
	d := p.Step(wakeTime, false)
	if !d.Woke || !d.SendNoise || d.Dead {
		t.Fatalf("on Doze wake expected Woke=true SendNoise=true Dead=false, got %+v", d)
	}

	// If pong arrives 1s later, stream must survive!
	p.NotePong(wakeTime.Add(1*time.Second), 42*time.Millisecond)
	d = p.Step(wakeTime.Add(2*time.Second), false)
	if d.Dead {
		t.Fatalf("stream died even after pong arrived on wake: %+v", d)
	}

	// Now test another Doze freeze where server does NOT reply within WakeGraceWindow (5s).
	wakeTime2 := wakeTime.Add(100 * time.Second)
	d = p.Step(wakeTime2, false)
	if d.Dead || !d.Woke {
		t.Fatalf("expected grace window on second wake, got %+v", d)
	}
	// After +6s (> 5s WakeGraceWindow) with no pong -> must be Dead.
	for sec := 1; sec <= 5; sec++ {
		d = p.Step(wakeTime2.Add(time.Duration(sec)*time.Second), false)
		if d.Dead {
			t.Fatalf("died inside 5s wake grace window at +%ds", sec)
		}
	}
	d = p.Step(wakeTime2.Add(6*time.Second), false)
	if !d.Dead {
		t.Fatalf("expected stream to die after 5s wake grace window expired, got %+v", d)
	}
}

func TestLivenessEWMARTTAndMissScoring(t *testing.T) {
	t0 := time.Unix(1700000000, 0)
	p := NewPlanner(t0, deterministicRand(0))

	p.NotePong(t0.Add(1*time.Second), 100*time.Millisecond)
	if got := p.EWMARTTMillis(); got != 100 {
		t.Fatalf("initial EWMA RTT = %.1f, want 100", got)
	}

	p.NotePong(t0.Add(2*time.Second), 20*time.Millisecond)
	// Alpha = 0.25 -> 100*0.75 + 20*0.25 = 80ms
	if got := p.EWMARTTMillis(); got < 79.9 || got > 80.1 {
		t.Fatalf("updated EWMA RTT = %.2f, want 80", got)
	}

	// Missed ping increases ConsecutiveMisses and adds 500 penalty per miss.
	p.NoteSendPing(t0.Add(10 * time.Second))
	p.NoteSendPing(t0.Add(18 * time.Second))
	if misses := p.ConsecutiveMisses(); misses != 1 {
		t.Fatalf("ConsecutiveMisses = %d, want 1", misses)
	}
	if score := p.Score(); score < 579 || score > 581 {
		t.Fatalf("Score = %.2f, want ~580", score)
	}

	// Receiving a pong resets consecutive misses to 0.
	p.NotePong(t0.Add(19*time.Second), 80*time.Millisecond)
	if misses := p.ConsecutiveMisses(); misses != 0 {
		t.Fatalf("ConsecutiveMisses after pong = %d, want 0", misses)
	}
}
