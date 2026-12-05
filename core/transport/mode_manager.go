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

// AutopilotConfig tunes hysteresis, probe frequency, and switch cooldowns for ModeAuto.
type AutopilotConfig struct {
	FailThreshold      int           // Consecutive direct failures before switching direct -> turn
	RecoverThreshold   int           // Consecutive successful 0x04 probes before switching turn -> direct
	ProbeInterval      time.Duration // Regular background direct probe cadence while on TURN
	FastVerifyInterval time.Duration // Shorter probe cadence after a single successful 0x04 hit
	SwitchCooldown     time.Duration // Minimum time between automatic transport switches
}

// DefaultAutopilotConfig returns production defaults balanced against mobile link flapping.
func DefaultAutopilotConfig() AutopilotConfig {
	return AutopilotConfig{
		FailThreshold:      3,
		RecoverThreshold:   2,
		ProbeInterval:      45 * time.Second,
		FastVerifyInterval: 15 * time.Second,
		SwitchCooldown:     20 * time.Second,
	}
}

func (c AutopilotConfig) normalized() AutopilotConfig {
	def := DefaultAutopilotConfig()
	if c.FailThreshold <= 0 {
		c.FailThreshold = def.FailThreshold
	}
	if c.RecoverThreshold <= 0 {
		c.RecoverThreshold = def.RecoverThreshold
	}
	if c.ProbeInterval <= 0 {
		c.ProbeInterval = def.ProbeInterval
	}
	if c.FastVerifyInterval <= 0 {
		c.FastVerifyInterval = def.FastVerifyInterval
	}
	if c.SwitchCooldown < 0 {
		c.SwitchCooldown = def.SwitchCooldown
	}
	return c
}

// ModeManager controls manual Direct/TURN locking and opt-in Autopilot transitions
// with hysteresis, cooldown, and physical network availability gating.
type ModeManager struct {
	mu               sync.Mutex
	cfg              AutopilotConfig
	configuredMode   Mode
	activeTransport  Mode // always ModeDirect or ModeTurn
	networkAvailable bool
	directFailures   int
	directSuccesses  int
	lastDirectProbe  time.Time
	lastSwitch       time.Time
}

// NewModeManager creates a ModeManager with default Autopilot settings.
func NewModeManager(initial Mode) *ModeManager {
	return NewModeManagerWithConfig(initial, DefaultAutopilotConfig())
}

// NewModeManagerWithConfig creates a ModeManager with explicit Autopilot tuning.
func NewModeManagerWithConfig(initial Mode, cfg AutopilotConfig) *ModeManager {
	active := ModeDirect
	if initial == ModeTurn {
		active = ModeTurn
	} else if initial != ModeDirect && initial != ModeAuto {
		initial = ModeDirect
	}
	return &ModeManager{
		cfg:              cfg.normalized(),
		configuredMode:   initial,
		activeTransport:  active,
		networkAvailable: true,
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

// SetNetworkAvailable tracks whether any physical uplink (Wi-Fi/Cellular) is present.
// When false, direct failures do not trigger TURN fallback and background probes pause.
func (m *ModeManager) SetNetworkAvailable(available bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.networkAvailable = available
	if !available {
		m.directSuccesses = 0
	}
}

// NotifyNetworkChanged resets failure counters on physical interface transitions (e.g. LTE -> Wi-Fi)
// and makes TURN -> direct verification eligible immediately on the next tick.
func (m *ModeManager) NotifyNetworkChanged(now time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.directFailures = 0
	m.directSuccesses = 0
	if m.configuredMode == ModeAuto && m.activeTransport == ModeTurn {
		m.lastDirectProbe = time.Time{}
	}
	_ = now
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
		m.lastSwitch = time.Time{}
		return target, true
	}
	return m.activeTransport, false
}

// ReportDirectFailure records a failed direct connectivity check while in ModeAuto.
// If turnAvailable is true, physical network is up, cooldown elapsed, and failures
// reach FailThreshold, it switches activeTransport to ModeTurn.
func (m *ModeManager) ReportDirectFailure(turnAvailable bool, now time.Time) (switchedTo Mode, changed bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.configuredMode != ModeAuto || m.activeTransport != ModeDirect || !m.networkAvailable {
		return m.activeTransport, false
	}
	m.directSuccesses = 0
	m.directFailures++
	if !turnAvailable || m.directFailures < m.cfg.FailThreshold {
		return m.activeTransport, false
	}
	if !m.lastSwitch.IsZero() && now.Sub(m.lastSwitch) < m.cfg.SwitchCooldown {
		return m.activeTransport, false
	}

	m.activeTransport = ModeTurn
	m.lastDirectProbe = now
	m.lastSwitch = now
	m.directFailures = 0
	return ModeTurn, true
}

// ReportDirectTrafficHealthy clears accumulated direct failure counters when direct traffic succeeds.
func (m *ModeManager) ReportDirectTrafficHealthy() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.directFailures = 0
}

// ShouldProbeDirect reports whether Autopilot should quietly send a single stateless
// 0x04 direct probe while running over TURN to check if direct connectivity returned.
func (m *ModeManager) ShouldProbeDirect(now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.configuredMode != ModeAuto || m.activeTransport != ModeTurn || !m.networkAvailable {
		return false
	}
	interval := m.cfg.ProbeInterval
	if m.directSuccesses > 0 {
		interval = m.cfg.FastVerifyInterval
	}
	if m.lastDirectProbe.IsZero() || now.Sub(m.lastDirectProbe) >= interval {
		m.lastDirectProbe = now
		return true
	}
	return false
}

// ReportDirectProbeFailure resets recovery hysteresis after a failed 0x04 probe.
func (m *ModeManager) ReportDirectProbeFailure() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.directSuccesses = 0
}

// ReportDirectProbeSuccess records a successful direct path probe while in ModeTurn.
// After consecutive successes meet RecoverThreshold and SwitchCooldown has elapsed, switches back to ModeDirect.
func (m *ModeManager) ReportDirectProbeSuccess() (switchedTo Mode, changed bool) {
	return m.ReportDirectProbeSuccessAt(time.Now())
}

// ReportDirectProbeSuccessAt is the deterministic-clock variant of ReportDirectProbeSuccess.
func (m *ModeManager) ReportDirectProbeSuccessAt(now time.Time) (switchedTo Mode, changed bool) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.configuredMode != ModeAuto || m.activeTransport != ModeTurn {
		return m.activeTransport, false
	}
	m.directSuccesses++
	if m.directSuccesses < m.cfg.RecoverThreshold {
		return m.activeTransport, false
	}
	if !m.lastSwitch.IsZero() && now.Sub(m.lastSwitch) < m.cfg.SwitchCooldown {
		return m.activeTransport, false
	}

	m.activeTransport = ModeDirect
	m.directSuccesses = 0
	m.directFailures = 0
	m.lastSwitch = now
	return ModeDirect, true
}
