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
