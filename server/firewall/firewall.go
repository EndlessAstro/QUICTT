// Package firewall best-effort opens the QUICTT UDP port in the host firewall.
//
// It exists because a server that listens on 0.0.0.0:56000 can still be
// unreachable when the host firewall (iptables/nftables/ufw/firewalld) drops
// inbound UDP. Cloud provider security groups are outside the host and cannot
// be changed from here, so callers should still tell the operator to open the
// port in the provider panel when no local backend applied a rule.
//
// Managers such as awg-manager and NDMS rebuild the INPUT chain on reload and
// silently drop foreign rules, so the daemon also runs a watchdog on top of
// RulePresent/EnsurePort.
package firewall

// Result reports the outcome of one firewall backend attempt.
type Result struct {
	// Backend is the tool name: iptables, nft, ufw, firewalld.
	Backend string
	// Applied is true when an inbound UDP accept rule is now in place (or was
	// already present).
	Applied bool
	// Detail is a short human-readable explanation for logs.
	Detail string
}

// RuleState reports whether an inbound UDP accept rule for the port is still in
// the live firewall.
type RuleState struct {
	// Present is true when at least one backend confirms the rule.
	Present bool
	// Checked is true when at least one backend could actually be inspected.
	// When it is false the caller cannot conclude anything and must not assume
	// the port is closed.
	Checked bool
	// Detail is a short human-readable explanation for logs.
	Detail string
}

// AnyApplied reports whether at least one backend confirmed the port is open.
func AnyApplied(results []Result) bool {
	for _, r := range results {
		if r.Applied {
			return true
		}
	}
	return false
}

// RulePresent checks whether the inbound UDP accept rule for port is currently
// in the live iptables INPUT chain (or the nftables equivalent).
func RulePresent(port int) RuleState {
	if port <= 0 || port > 65535 {
		return RuleState{Detail: "invalid UDP port"}
	}
	return rulePresent(port)
}

// EnsurePort re-applies the inbound UDP accept rule for port and reports what
// the live firewall looks like afterwards.
func EnsurePort(port int) ([]Result, RuleState) {
	results := OpenUDP(port)
	state := RulePresent(port)
	if state.Checked && !state.Present {
		state.Detail = "rule missing after apply"
	}
	return results, state
}

// RulePresentTCP checks whether the inbound TCP accept rule for port is in the
// live firewall. It is used for the Web UI port, which NDMS drops just as
// eagerly as the tunnel port.
func RulePresentTCP(port int) RuleState {
	if port <= 0 || port > 65535 {
		return RuleState{Detail: "invalid TCP port"}
	}
	return rulePresentProto(port, "tcp")
}

// EnsureTCPPort re-applies the inbound TCP accept rule for port and reports
// the resulting state.
func EnsureTCPPort(port int) ([]Result, RuleState) {
	results := OpenTCP(port)
	state := RulePresentTCP(port)
	if state.Checked && !state.Present {
		state.Detail = "rule missing after apply"
	}
	return results, state
}

// BinPath returns the iptables binary the server uses. Entware routers keep it
// in /opt/sbin, which is exactly the binary NDMS and awg-manager write to.
func BinPath() string {
	return iptablesBin()
}
