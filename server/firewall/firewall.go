// Package firewall best-effort opens the QUICTT UDP port in the host firewall.
//
// It exists because a server that listens on 0.0.0.0:56000 can still be
// unreachable when the host firewall (iptables/nftables/ufw/firewalld) drops
// inbound UDP. Cloud provider security groups are outside the host and cannot
// be changed from here, so callers should still tell the operator to open the
// port in the provider panel when no local backend applied a rule.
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

// AnyApplied reports whether at least one backend confirmed the port is open.
func AnyApplied(results []Result) bool {
	for _, r := range results {
		if r.Applied {
			return true
		}
	}
	return false
}
