package firewall

import "testing"

func TestAnyApplied(t *testing.T) {
	if AnyApplied(nil) {
		t.Fatal("AnyApplied(nil) = true, want false")
	}
	if AnyApplied([]Result{{Backend: "iptables"}}) {
		t.Fatal("AnyApplied(no applied) = true, want false")
	}
	if !AnyApplied([]Result{{Backend: "iptables", Applied: true}}) {
		t.Fatal("AnyApplied(applied) = false, want true")
	}
}

func TestOpenUDPRejectsInvalidPort(t *testing.T) {
	for _, port := range []int{-1, 0, 70000} {
		results := OpenUDP(port)
		if AnyApplied(results) {
			t.Fatalf("OpenUDP(%d) reported an applied rule", port)
		}
	}
}

func TestOpenUDPReturnsResult(t *testing.T) {
	results := OpenUDP(56000)
	if len(results) == 0 {
		t.Fatal("OpenUDP returned no diagnostics")
	}
	for _, r := range results {
		if r.Backend == "" {
			t.Fatal("result has empty backend name")
		}
	}
}

func TestRulePresentRejectsInvalidPort(t *testing.T) {
	for _, port := range []int{-1, 0, 70000} {
		state := RulePresent(port)
		if state.Checked || state.Present {
			t.Fatalf("RulePresent(%d) = %+v, want unchecked", port, state)
		}
	}
}

func TestRulePresentReportsState(t *testing.T) {
	state := RulePresent(56000)
	if state.Detail == "" {
		t.Fatal("RulePresent returned no detail")
	}
	if state.Present && !state.Checked {
		t.Fatal("Present implies Checked")
	}
}
