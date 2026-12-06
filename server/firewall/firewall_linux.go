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
	if port <= 0 || port > 65535 {
		return []Result{{Backend: "config", Detail: fmt.Sprintf("invalid UDP port %d", port)}}
	}
	results := []Result{
		tryIPTables(port),
		tryUFW(port),
		tryFirewalld(port),
	}
	if !AnyApplied(results) {
		results = append(results, tryNFT(port))
	}
	return results
}

func tryIPTables(port int) Result {
	const name = "iptables"
	bin := findBin(name, "/opt/sbin/iptables", "/usr/sbin/iptables", "/sbin/iptables", "/usr/bin/iptables")
	if bin == "" {
		return Result{Backend: name, Detail: "not installed"}
	}
	rule := []string{"-p", "udp", "--dport", strconv.Itoa(port), "-j", "ACCEPT"}
	if _, err := iptables(bin, append([]string{"-C", "INPUT"}, rule...)...); err == nil {
		return Result{Backend: name, Applied: true, Detail: "INPUT accept rule already present"}
	}
	if out, err := iptables(bin, append([]string{"-I", "INPUT", "1"}, rule...)...); err != nil {
		return Result{Backend: name, Detail: compact(out, err)}
	}
	return Result{Backend: name, Applied: true, Detail: "inserted INPUT accept rule for udp/" + strconv.Itoa(port)}
}

func tryNFT(port int) Result {
	const name = "nft"
	bin := findBin(name, "/usr/sbin/nft", "/sbin/nft", "/usr/bin/nft")
	if bin == "" {
		return Result{Backend: name, Detail: "not installed"}
	}
	p := strconv.Itoa(port)
	if _, err := run(bin, "add", "rule", "inet", "filter", "input", "udp", "dport", p, "accept"); err == nil {
		return Result{Backend: name, Applied: true, Detail: "added inet filter input rule for udp/" + p}
	}
	if _, err := run(bin, "add", "rule", "ip", "filter", "INPUT", "udp", "dport", p, "accept"); err == nil {
		return Result{Backend: name, Applied: true, Detail: "added ip filter INPUT rule for udp/" + p}
	}
	return Result{Backend: name, Detail: "no matching inet/ip filter input chain (open udp/" + p + " manually)"}
}

func tryUFW(port int) Result {
	const name = "ufw"
	bin := findBin(name, "/usr/sbin/ufw", "/sbin/ufw", "/usr/bin/ufw")
	if bin == "" {
		return Result{Backend: name, Detail: "not installed"}
	}
	status, _ := run(bin, "status")
	if !strings.Contains(strings.ToLower(status), "status: active") {
		return Result{Backend: name, Detail: "inactive"}
	}
	spec := strconv.Itoa(port) + "/udp"
	if out, err := run(bin, "allow", spec); err != nil {
		return Result{Backend: name, Detail: compact(out, err)}
	}
	return Result{Backend: name, Applied: true, Detail: "allowed " + spec}
}

func tryFirewalld(port int) Result {
	const name = "firewalld"
	bin := findBin(name, "/usr/bin/firewall-cmd", "/usr/sbin/firewall-cmd", "/bin/firewall-cmd", "/sbin/firewall-cmd")
	if bin == "" {
		return Result{Backend: name, Detail: "not installed"}
	}
	state, _ := run(bin, "--state")
	if !strings.Contains(strings.ToLower(state), "running") {
		return Result{Backend: name, Detail: "not running"}
	}
	spec := strconv.Itoa(port) + "/udp"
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
