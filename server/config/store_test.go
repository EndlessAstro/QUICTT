package config

import (
	"testing"
	"time"

	"github.com/EndlessAstro/QUICTT/core/protocol"
)

func TestStoreInitGeneratesCertPinAndPersists(t *testing.T) {
	dir := t.TempDir()
	st, err := LoadOrInit(dir)
	if err != nil {
		t.Fatalf("LoadOrInit 1: %v", err)
	}
	cfg1 := st.Config()
	if len(cfg1.ObfsKey) != 64 || len(cfg1.CertPin) != 64 {
		t.Fatalf("unexpected key/pin lengths: obfs=%d pin=%d", len(cfg1.ObfsKey), len(cfg1.CertPin))
	}
	if cfg1.InterfaceTag != DefaultInterfaceTag || cfg1.WebUIAddr != DefaultWebUIAddr {
		t.Fatalf("unexpected defaults: %+v", cfg1)
	}

	// Reload from disk and verify exact same cert_pin and obfs_key.
	st2, err := LoadOrInit(dir)
	if err != nil {
		t.Fatalf("LoadOrInit 2: %v", err)
	}
	cfg2 := st2.Config()
	if cfg2.ObfsKey != cfg1.ObfsKey || cfg2.CertPin != cfg1.CertPin {
		t.Fatalf("reloaded keys mismatch")
	}
}

func TestStoreNormalizesWebUIAddr(t *testing.T) {
	cases := map[string]string{
		// A bare IP would otherwise be read as "this port on every interface"
		// and silently keep the panel unreachable from the LAN.
		"192.168.1.1":         "192.168.1.1:2223",
		"0.0.0.0:2223":        "0.0.0.0:2223",
		":2224":               ":2224",
		"127.0.0.1:8080":      "127.0.0.1:8080",
		"192.168.1.1:22230":   "192.168.1.1:22230",
		"myrouter.local:2223": "myrouter.local:2223",
	}
	for in, want := range cases {
		if got := normalizeWebUIAddr(in); got != want {
			t.Fatalf("normalizeWebUIAddr(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStoreClientCRUDIPAllocationAndAuthStates(t *testing.T) {
	dir := t.TempDir()
	st, err := LoadOrInit(dir)
	if err != nil {
		t.Fatalf("LoadOrInit: %v", err)
	}
	if err := st.UpdateNetwork("myrouter.netcraze.pro", "QUICTT", 1280); err != nil {
		t.Fatalf("UpdateNetwork: %v", err)
	}

	now := time.Unix(1796400000, 0)
	c1, err := st.AddClient("Phone-1", 0)
	if err != nil {
		t.Fatalf("AddClient 1: %v", err)
	}
	c2, err := st.AddClient("Phone-2", now.Add(time.Hour).Unix())
	if err != nil {
		t.Fatalf("AddClient 2: %v", err)
	}
	if c1.AssignedIP != "10.77.0.2" || c2.AssignedIP != "10.77.0.3" {
		t.Fatalf("unexpected assigned IPs: c1=%s c2=%s", c1.AssignedIP, c2.AssignedIP)
	}

	// Valid auth.
	if rec, code := st.Authenticate(c1.Token, now); code != "" || rec.ID != c1.ID {
		t.Fatalf("expected OK auth, got code=%q rec=%+v", code, rec)
	}
	// Wrong token.
	if _, code := st.Authenticate("bad-token", now); code != "wrong_token" {
		t.Fatalf("expected wrong_token, got %q", code)
	}
	// Disabled client.
	if err := st.SetClientDisabled(c1.ID, true); err != nil {
		t.Fatalf("SetClientDisabled: %v", err)
	}
	if _, code := st.Authenticate(c1.Token, now); code != "disabled" {
		t.Fatalf("expected disabled, got %q", code)
	}
	// Expired client.
	if _, code := st.Authenticate(c2.Token, now.Add(2*time.Hour)); code != "expired" {
		t.Fatalf("expected expired, got %q", code)
	}

	// URI generation and decode round-trip with CrazeDNS host.
	uri, err := st.ClientURI(c2.ID, "", "direct")
	if err != nil {
		t.Fatalf("ClientURI: %v", err)
	}
	prof, err := protocol.DecodeURI(uri)
	if err != nil {
		t.Fatalf("DecodeURI: %v", err)
	}
	if prof.Host != "myrouter.netcraze.pro" || prof.Token != c2.Token || prof.CertPin != st.Config().CertPin {
		t.Fatalf("decoded profile mismatch: %+v", prof)
	}

	// Remove client.
	if err := st.RemoveClient(c1.ID); err != nil {
		t.Fatalf("RemoveClient: %v", err)
	}
	if len(st.ListClients()) != 1 {
		t.Fatalf("expected 1 client left, got %d", len(st.ListClients()))
	}
}

func TestClientURIEmbedsVKTeamsMarkerOnly(t *testing.T) {
	st, err := LoadOrInit(t.TempDir())
	if err != nil {
		t.Fatalf("LoadOrInit: %v", err)
	}
	rec, err := st.AddClient("phone", 0, protocol.VKTeamsMarkerValue)
	if err != nil {
		t.Fatalf("AddClient: %v", err)
	}
	if rec.VK != protocol.VKTeamsMarkerValue {
		t.Fatalf("stored VK = %q, want %q", rec.VK, protocol.VKTeamsMarkerValue)
	}

	uri, err := st.ClientURI(rec.ID, "", "turn")
	if err != nil {
		t.Fatalf("ClientURI: %v", err)
	}
	prof, err := protocol.DecodeURI(uri)
	if err != nil {
		t.Fatalf("DecodeURI: %v", err)
	}
	if prof.VK != protocol.VKTeamsMarkerValue {
		t.Fatalf("profile VK = %q, want %q", prof.VK, protocol.VKTeamsMarkerValue)
	}

	overrideURI, err := st.ClientURI(rec.ID, "", "turn", protocol.VKTeamsMarkerValue)
	if err != nil {
		t.Fatalf("ClientURI override: %v", err)
	}
	override, err := protocol.DecodeURI(overrideURI)
	if err != nil {
		t.Fatalf("DecodeURI override: %v", err)
	}
	if override.VK != protocol.VKTeamsMarkerValue {
		t.Fatalf("override VK = %q", override.VK)
	}

	// A VK Teams profile must default to the TURN pool: dialing it directly
	// defeats the whole purpose of the marker.
	defaultURI, err := st.ClientURI(rec.ID, "", "")
	if err != nil {
		t.Fatalf("ClientURI default mode: %v", err)
	}
	defProf, err := protocol.DecodeURI(defaultURI)
	if err != nil {
		t.Fatalf("DecodeURI default mode: %v", err)
	}
	if defProf.Mode != "turn" {
		t.Fatalf("VK Teams profile default mode = %q, want turn", defProf.Mode)
	}

	// VK disabled anonymous call joins: links and hashes must be rejected.
	for _, bad := range []string{
		"https://vk.com/call/join/abcDEF123",
		"overrideHash7",
		"https://vk.com/call/join/abcDEF123\nhttps://vk.com/call/join/secondHash8",
		"https://oauth.vk.com/blank.html#access_token=vk1.a.secret",
		"goodHash1\ntoken=leak",
	} {
		if _, err := st.AddClient("bad", 0, bad); err == nil {
			t.Fatalf("expected %q to be rejected", bad)
		}
	}
}
