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

func TestClientURIEmbedsVKHashOnly(t *testing.T) {
	st, err := LoadOrInit(t.TempDir())
	if err != nil {
		t.Fatalf("LoadOrInit: %v", err)
	}
	const link = "https://vk.com/call/join/abcDEF123"
	rec, err := st.AddClient("phone", 0, link)
	if err != nil {
		t.Fatalf("AddClient: %v", err)
	}
	if rec.VK != link {
		t.Fatalf("stored VK = %q, want %q", rec.VK, link)
	}

	uri, err := st.ClientURI(rec.ID, "", "turn")
	if err != nil {
		t.Fatalf("ClientURI: %v", err)
	}
	prof, err := protocol.DecodeURI(uri)
	if err != nil {
		t.Fatalf("DecodeURI: %v", err)
	}
	if prof.VK != link {
		t.Fatalf("profile VK = %q, want %q", prof.VK, link)
	}

	overrideURI, err := st.ClientURI(rec.ID, "", "turn", "overrideHash7")
	if err != nil {
		t.Fatalf("ClientURI override: %v", err)
	}
	override, err := protocol.DecodeURI(overrideURI)
	if err != nil {
		t.Fatalf("DecodeURI override: %v", err)
	}
	if override.VK != "overrideHash7" {
		t.Fatalf("override VK = %q", override.VK)
	}

	multi := link + "\nhttps://vk.com/call/join/secondHash8"
	multiRec, err := st.AddClient("phone-multi", 0, multi)
	if err != nil {
		t.Fatalf("AddClient multiple VK links: %v", err)
	}
	multiURI, err := st.ClientURI(multiRec.ID, "", "turn")
	if err != nil {
		t.Fatalf("ClientURI multiple VK links: %v", err)
	}
	multiProf, err := protocol.DecodeURI(multiURI)
	if err != nil {
		t.Fatalf("DecodeURI multiple VK links: %v", err)
	}
	if multiProf.VK != multi {
		t.Fatalf("multi profile VK = %q, want %q", multiProf.VK, multi)
	}
	if links, err := protocol.ParseVKLinks(multiProf.VK); err != nil || len(links) != 2 {
		t.Fatalf("ParseVKLinks = %v, %v", links, err)
	}

	if _, err := st.AddClient("bad", 0, "https://oauth.vk.com/blank.html#access_token=vk1.a.secret"); err == nil {
		t.Fatal("access tokens must be rejected")
	}
	if _, err := st.AddClient("bad-multi", 0, "goodHash1\ntoken=leak"); err == nil {
		t.Fatal("a token hidden in a multi-link field must be rejected")
	}
}
