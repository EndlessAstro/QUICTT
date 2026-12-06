//go:build !linux

package firewall

import "runtime"

// OpenUDP is a no-op outside Linux: automatic firewall management is only
// implemented for the Linux targets QUICTT ships (Entware router, VPS).
func OpenUDP(port int) []Result {
	if port <= 0 {
		return []Result{{Backend: "config", Detail: "invalid UDP port"}}
	}
	return []Result{{
		Backend: "firewall",
		Detail:  "automatic firewall setup is only supported on Linux (host is " + runtime.GOOS + ")",
	}}
}

// OpenTCP is a no-op outside Linux, mirroring OpenUDP.
func OpenTCP(port int) []Result {
	if port <= 0 {
		return []Result{{Backend: "config", Detail: "invalid TCP port"}}
	}
	return []Result{{
		Backend: "firewall",
		Detail:  "automatic firewall setup is only supported on Linux (host is " + runtime.GOOS + ")",
	}}
}

// iptablesBin is empty outside Linux: there is nothing to inspect.
func iptablesBin() string { return "" }

// rulePresent cannot inspect a firewall outside Linux.
func rulePresent(port int) RuleState {
	return RuleState{Detail: "automatic firewall inspection is only supported on Linux"}
}

// rulePresentProto cannot inspect a firewall outside Linux.
func rulePresentProto(port int, proto string) RuleState {
	return RuleState{Detail: "automatic firewall inspection is only supported on Linux"}
}
