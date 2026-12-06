//go:build linux

package firewall

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

// OpenUDP tries every known local firewall backend to allow inbound UDP on
// port. It never returns an error: a host without a supported firewall simply
// yields results that say so. The returned slice is meant for logging.
func OpenUDP(port int) []Result {
	return openPort(port, "udp")
}

// OpenTCP tries every known local firewall backend to allow inbound TCP on
// port (the Web UI listens there). Same best-effort contract as OpenUDP.
func OpenTCP(port int) []Result {
	return openPort(port, "tcp")
}

func openPort(port int, proto string) []Result {
	if port <= 0 || port > 65535 {
		return []Result{{Backend: "config", Detail: fmt.Sprintf("invalid %s port %d", proto, port)}}
	}
	results := []Result{
		tryIPTables(port, proto),
		tryUFW(port, proto),
		tryFirewalld(port, proto),
	}
	if !AnyApplied(results) {
		results = append(results, tryNFT(port, proto))
	}
	return results
}

func tryIPTables(port int, proto string) Result {
	const name = "iptables"
	bin := iptablesBin()
	if bin == "" {
		return Result{Backend: name, Detail: "not installed"}
	}
	rule := []string{"-p", proto, "--dport", strconv.Itoa(port), "-j", "ACCEPT"}
	if _, err := iptables(bin, append([]string{"-C", "INPUT"}, rule...)...); err == nil {
		return Result{Backend: name, Applied: true, Detail: "INPUT accept rule already present"}
	}
	if out, err := iptables(bin, append([]string{"-I", "INPUT", "1"}, rule...)...); err != nil {
		return Result{Backend: name, Detail: compact(out, err)}
	}
	return Result{Backend: name, Applied: true, Detail: "inserted INPUT accept rule for " + proto + "/" + strconv.Itoa(port) + " via " + bin}
}

// iptablesBin resolves the iptables binary. Entware keeps it in /opt/sbin and
// the router's NDMS/awg-manager rules live in the very same backend, so this
// path is preferred over whatever $PATH says.
func iptablesBin() string {
	return findBin("iptables", "/opt/sbin/iptables", "/usr/sbin/iptables", "/sbin/iptables", "/usr/bin/iptables")
}

func rulePresent(port int) RuleState {
	return rulePresentProto(port, "udp")
}

func rulePresentProto(port int, proto string) RuleState {
	if bin := iptablesBin(); bin != "" {
		rule := []string{"-p", proto, "--dport", strconv.Itoa(port), "-j", "ACCEPT"}
		if _, err := iptables(bin, append([]string{"-C", "INPUT"}, rule...)...); err == nil {
			return RuleState{Present: true, Checked: true, Detail: "INPUT accept rule present"}
		} else if out, checkErr := iptables(bin, append([]string{"-S", "INPUT"}, rule...)...); checkErr == nil && strings.Contains(out, strconv.Itoa(port)) {
			return RuleState{Present: true, Checked: true, Detail: "INPUT accept rule present"}
		} else if !iptablesUsable(bin) {
			return RuleState{Detail: "iptables not usable: " + compact(out, checkErr)}
		}
		return RuleState{Checked: true, Detail: "INPUT accept rule for " + proto + "/" + strconv.Itoa(port) + " is missing"}
	}
	if bin := findBin("nft", "/usr/sbin/nft", "/sbin/nft", "/usr/bin/nft"); bin != "" {
		if out, err := run(bin, "list", "ruleset"); err == nil {
			if strings.Contains(out, "dport "+strconv.Itoa(port)) && strings.Contains(out, "accept") {
				return RuleState{Present: true, Checked: true, Detail: "nftables accept rule present"}
			}
			return RuleState{Checked: true, Detail: "nftables accept rule for " + proto + "/" + strconv.Itoa(port) + " is missing"}
		}
	}
	return RuleState{Detail: "no inspectable firewall backend"}
}

// iptablesUsable reports whether the binary can read the INPUT chain at all.
// Without it a failed -C only means "cannot tell", not "rule missing".
func iptablesUsable(bin string) bool {
	_, err := iptables(bin, "-S", "INPUT")
	return err == nil
}

func tryNFT(port int, proto string) Result {
	const name = "nft"
	bin := findBin(name, "/usr/sbin/nft", "/sbin/nft", "/usr/bin/nft")
	if bin == "" {
		return Result{Backend: name, Detail: "not installed"}
	}
	p := strconv.Itoa(port)
	if _, err := run(bin, "add", "rule", "inet", "filter", "input", proto, "dport", p, "accept"); err == nil {
		return Result{Backend: name, Applied: true, Detail: "added inet filter input rule for " + proto + "/" + p}
	}
	if _, err := run(bin, "add", "rule", "ip", "filter", "INPUT", proto, "dport", p, "accept"); err == nil {
		return Result{Backend: name, Applied: true, Detail: "added ip filter INPUT rule for " + proto + "/" + p}
	}
	return Result{Backend: name, Detail: "no matching inet/ip filter input chain (open " + proto + "/" + p + " manually)"}
}

func tryUFW(port int, proto string) Result {
	const name = "ufw"
	bin := findBin(name, "/usr/sbin/ufw", "/sbin/ufw", "/usr/bin/ufw")
	if bin == "" {
		return Result{Backend: name, Detail: "not installed"}
	}
	status, _ := run(bin, "status")
	if !strings.Contains(strings.ToLower(status), "status: active") {
		return Result{Backend: name, Detail: "inactive"}
	}
	spec := strconv.Itoa(port) + "/" + proto
	if out, err := run(bin, "allow", spec); err != nil {
		return Result{Backend: name, Detail: compact(out, err)}
	}
	return Result{Backend: name, Applied: true, Detail: "allowed " + spec}
}

func tryFirewalld(port int, proto string) Result {
	const name = "firewalld"
	bin := findBin(name, "/usr/bin/firewall-cmd", "/usr/sbin/firewall-cmd", "/bin/firewall-cmd", "/sbin/firewall-cmd")
	if bin == "" {
		return Result{Backend: name, Detail: "not installed"}
	}
	state, _ := run(bin, "--state")
	if !strings.Contains(strings.ToLower(state), "running") {
		return Result{Backend: name, Detail: "not running"}
	}
	spec := strconv.Itoa(port) + "/" + proto
	if out, err := run(bin, "--permanent", "--add-port="+spec); err != nil {
		return Result{Backend: name, Detail: compact(out, err)}
	}
	_, _ = run(bin, "--reload")
	return Result{Backend: name, Applied: true, Detail: "added permanent port " + spec}
}

func findBin(name string, candidates ...string) string {
	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return ""
}

func run(bin string, args ...string) (string, error) {
	out, err := exec.Command(bin, args...).CombinedOutput()
	return string(out), err
}

// iptables waits for the xtables lock (-w) and retries without it on old
// binaries that do not understand the flag.
func iptables(bin string, args ...string) (string, error) {
	out, err := run(bin, append([]string{"-w", "5"}, args...)...)
	if err == nil {
		return out, nil
	}
	low := strings.ToLower(out)
	if strings.Contains(low, "unknown option") || strings.Contains(low, "invalid option") || strings.Contains(low, "unrecognized option") {
		return run(bin, args...)
	}
	return out, err
}

func compact(out string, err error) string {
	msg := strings.TrimSpace(out)
	if msg == "" && err != nil {
		msg = err.Error()
	}
	if len(msg) > 200 {
		msg = msg[:200] + "…"
	}
	if msg == "" {
		msg = "unknown error"
	}
	return msg
}
