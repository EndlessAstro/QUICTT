package transport

import (
	"testing"
	"time"
)

func TestModeManagerManualOverrideStaysPinned(t *testing.T) {
	mm := NewModeManager(ModeDirect)
	if mm.ActiveTransport() != ModeDirect {
		t.Fatalf("initial active = %s, want direct", mm.ActiveTransport())
	}

	t0 := time.Unix(1700000000, 0)
	for i := 0; i < 10; i++ {
		if _, changed := mm.ReportDirectFailure(true, t0.Add(time.Duration(i)*time.Second)); changed {
			t.Fatalf("manual ModeDirect must never auto-switch to TURN")
		}
	}

	if active, changed := mm.SetConfiguredMode(ModeTurn); !changed || active != ModeTurn {
		t.Fatalf("expected switch to ModeTurn, got active=%s changed=%v", active, changed)
	}
	if mm.ShouldProbeDirect(t0.Add(10 * time.Minute)) {
		t.Fatalf("manual ModeTurn must not run Autopilot probes")
	}
	if _, changed := mm.ReportDirectProbeSuccessAt(t0.Add(10 * time.Minute)); changed {
		t.Fatalf("manual ModeTurn must never auto-switch to Direct")
	}
}

func TestModeManagerAutopilotHysteresisCooldownAndOfflineGate(t *testing.T) {
	cfg := AutopilotConfig{
		FailThreshold:      3,
		RecoverThreshold:   2,
		ProbeInterval:      45 * time.Second,
		FastVerifyInterval: 15 * time.Second,
		SwitchCooldown:     20 * time.Second,
	}
	mm := NewModeManagerWithConfig(ModeAuto, cfg)
	t0 := time.Unix(1700000000, 0)

	// Offline state suppresses failure accumulation (airplane mode / network loss).
	mm.SetNetworkAvailable(false)
	for i := 0; i < 5; i++ {
		if _, changed := mm.ReportDirectFailure(true, t0.Add(time.Duration(i)*time.Second)); changed {
			t.Fatalf("offline failure must not trigger TURN fallback")
		}
	}
	mm.SetNetworkAvailable(true)

	// 2 failures -> stay direct, 3rd -> switch to TURN.
	if _, changed := mm.ReportDirectFailure(true, t0); changed {
		t.Fatalf("switched on failure #1")
	}
	if _, changed := mm.ReportDirectFailure(true, t0.Add(1*time.Second)); changed {
		t.Fatalf("switched on failure #2")
	}
	active, changed := mm.ReportDirectFailure(true, t0.Add(2*time.Second))
	if !changed || active != ModeTurn {
		t.Fatalf("expected fallback to TURN on failure #3, got active=%s changed=%v", active, changed)
	}

	// Probe suppressed before ProbeInterval (45s).
	if mm.ShouldProbeDirect(t0.Add(30 * time.Second)) {
		t.Fatalf("probe fired too early before 45s")
	}
	// First probe fires at +47s.
	tProbe1 := t0.Add(47 * time.Second)
	if !mm.ShouldProbeDirect(tProbe1) {
		t.Fatalf("expected probe at +47s")
	}
	// 1st probe success does not switch yet (hysteresis RecoverThreshold=2).
	if active, changed := mm.ReportDirectProbeSuccessAt(tProbe1); changed || active != ModeTurn {
		t.Fatalf("expected hysteresis hold after 1 probe success, got %s changed=%v", active, changed)
	}
	// FastVerifyInterval (15s) allows second verification sooner than 45s.
	if mm.ShouldProbeDirect(tProbe1.Add(10 * time.Second)) {
		t.Fatalf("fast verify fired before 15s")
	}
	tProbe2 := tProbe1.Add(16 * time.Second)
	if !mm.ShouldProbeDirect(tProbe2) {
		t.Fatalf("expected fast verify probe at +16s")
	}
	// Probe fails in between -> resets streak!
	mm.ReportDirectProbeFailure()
	if _, changed := mm.ReportDirectProbeSuccessAt(tProbe2.Add(45 * time.Second)); changed {
		t.Fatalf("streak was not reset after probe failure")
	}
	// Second consecutive success -> switches back to ModeDirect.
	active, changed = mm.ReportDirectProbeSuccessAt(tProbe2.Add(61 * time.Second))
	if !changed || active != ModeDirect {
		t.Fatalf("expected recovery to Direct, got active=%s changed=%v", active, changed)
	}

	// SwitchCooldown prevents immediate ping-pong within 20s of recovery.
	tSwitch := tProbe2.Add(61 * time.Second)
	for i := 0; i < 4; i++ {
		if _, changed := mm.ReportDirectFailure(true, tSwitch.Add(time.Duration(i)*time.Second)); changed {
			t.Fatalf("switched inside SwitchCooldown window")
		}
	}
}

func TestModeManagerNetworkHandoffSchedulesProbe(t *testing.T) {
	mm := NewModeManager(ModeAuto)
	t0 := time.Unix(1700000000, 0)
	mm.ReportDirectFailure(true, t0)
	mm.ReportDirectFailure(true, t0)
	if active, changed := mm.ReportDirectFailure(true, t0); !changed || active != ModeTurn {
		t.Fatalf("expected initial fallback to TURN")
	}
	if mm.ShouldProbeDirect(t0.Add(5 * time.Second)) {
		t.Fatalf("should wait for ProbeInterval without network handoff")
	}
	// Physical network changed from LTE to Wi-Fi -> immediately eligible to probe Direct.
	mm.NotifyNetworkChanged(t0.Add(6 * time.Second))
	if !mm.ShouldProbeDirect(t0.Add(6 * time.Second)) {
		t.Fatalf("expected immediate probe eligibility after physical network change")
	}
}
