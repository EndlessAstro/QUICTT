package transport

import (
	"sync"
	"time"
)

// Mode selects how QUICTT connects to the server.
type Mode string

const (
	ModeDirect Mode = "direct"
	ModeTurn   Mode = "turn"
	ModeAuto   Mode = "auto"
)

const (
	autoFailThreshold     = 3
	autoRecoverThreshold  = 2
	autoDirectProbePeriod = 90 * time.Second
)

// ModeManager controls manual Direct/TURN locking and opt-in Autopilot transitions
// with hysteresis to avoid flapping on jittery mobile links.
type ModeManager struct {
	mu               sync.Mutex
	configuredMode   Mode
	activeTransport  Mode // always ModeDirect or ModeTurn
	directFailures   int
	directSuccesses  int
	lastDirectProbe  time.Time
}

// NewModeManager creates a ModeManager for the initial configured mode.
func NewModeManager(initial Mode) *ModeManager {
	active := ModeDirect
	if initial == ModeTurn {
		active = ModeTurn
	} else if initial != ModeDirect && initial != ModeAuto {
		initial = ModeDirect
	}
	return &ModeManager{
		configuredMode:  initial,
		activeTransport: active,
	}
}

// ConfiguredMode returns the user-selected mode (direct, turn, or auto).
func (m *ModeManager) ConfiguredMode() Mode {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.configuredMode
}

// ActiveTransport returns the currently active transport (ModeDirect or ModeTurn).
func (m *ModeManager) ActiveTransport() Mode {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.activeTransport
}

// SetConfiguredMode locks Direct or TURN manually, or enables opt-in Autopilot.
// Returns true if the active transport needs to change immediately.
func (m *ModeManager) SetConfiguredMode(mode Mode) (newActive Mode, changed bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.configuredMode = mode
	m.directFailures = 0
	m.directSuccesses = 0

	var target Mode
	switch mode {
	case ModeTurn:
		target = ModeTurn
	case ModeDirect, ModeAuto:
		target = ModeDirect
	default:
		m.configuredMode = ModeDirect
		target = ModeDirect
	}

	if target != m.activeTransport {
		m.activeTransport = target
		return target, true
	}
	return m.activeTransport, false
}

// ReportDirectFailure records a failed direct connectivity check while in ModeAuto.
// If whitelistAvailable is true and failures reach the hysteresis threshold, switches to ModeTurn.
func (m *ModeManager) ReportDirectFailure(whitelistAvailable bool, now time.Time) (switchedTo Mode, changed bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.configuredMode != ModeAuto || m.activeTransport != ModeDirect {
		return m.activeTransport, false
	}
	m.directSuccesses = 0
	m.directFailures++
	if whitelistAvailable && m.directFailures >= autoFailThreshold {
		m.activeTransport = ModeTurn
		m.lastDirectProbe = now
		m.directFailures = 0
		return ModeTurn, true
	}
	return m.activeTransport, false
}

// ShouldProbeDirect reports whether Autopilot should quietly send a single direct probe
// while running over TURN to check if whitelist restrictions have lifted.
func (m *ModeManager) ShouldProbeDirect(now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.configuredMode != ModeAuto || m.activeTransport != ModeTurn {
		return false
	}
	if m.lastDirectProbe.IsZero() || now.Sub(m.lastDirectProbe) >= autoDirectProbePeriod {
		m.lastDirectProbe = now
		return true
	}
	return false
}

// ReportDirectProbeSuccess records a successful direct path probe while in ModeTurn.
// After consecutive successes meet the hysteresis threshold, switches back to ModeDirect.
func (m *ModeManager) ReportDirectProbeSuccess() (switchedTo Mode, changed bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.configuredMode != ModeAuto || m.activeTransport != ModeTurn {
		return m.activeTransport, false
	}
	m.directSuccesses++
	if m.directSuccesses >= autoRecoverThreshold {
		m.activeTransport = ModeDirect
		m.directSuccesses = 0
		m.directFailures = 0
		return ModeDirect, true
	}
	return m.activeTransport, false
}
