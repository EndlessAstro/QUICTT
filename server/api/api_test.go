package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/EndlessAstro/QUICTT/core/protocol"
	"github.com/EndlessAstro/QUICTT/server/config"
	"github.com/EndlessAstro/QUICTT/server/daemon"
	"github.com/EndlessAstro/QUICTT/server/ndms"
	"github.com/gorilla/websocket"
)

type fakeDaemon struct {
	mu        sync.Mutex
	active    []daemon.ActiveClientSnapshot
	dropped   uint64
	fwPresent bool
	fwChecked bool
	fwDetail  string
}

func (f *fakeDaemon) FirewallRuleState() (present, checked bool, detail string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fwPresent, f.fwChecked, f.fwDetail
}

func (f *fakeDaemon) WebFirewallRuleState() (present, checked bool, detail string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return true, true, "tcp/2223 accept rule present"
}

func (f *fakeDaemon) ActiveClients() []daemon.ActiveClientSnapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]daemon.ActiveClientSnapshot(nil), f.active...)
}

func (f *fakeDaemon) DroppedPackets() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dropped
}

func (f *fakeDaemon) ReceivedPackets() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dropped
}

type fakeTagUpdater struct {
	mu      sync.Mutex
	calls   []string
	lastTag string
}

func (f *fakeTagUpdater) UpdateTag(_ context.Context, ndmsName, newTag string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, ndmsName+":"+newTag)
	f.lastTag = newTag
	return nil
}

func newTestAPIServer(t *testing.T, releaseURL string) (*Server, *config.Store, *fakeDaemon, *fakeTagUpdater) {
	t.Helper()
	store, err := config.LoadOrInit(t.TempDir())
	if err != nil {
		t.Fatalf("LoadOrInit: %v", err)
	}
	fd := &fakeDaemon{
		dropped: 7,
	}
	ft := &fakeTagUpdater{}
	logs := NewLogBuffer(50)
	logs.Append("[QUICTT] server initialized")

	srv, err := NewServer(store, fd, logs, ft, RuntimeInfo{
		Version:         "v0.2.0",
		StartTime:       time.Now().Add(-15 * time.Second),
		TUNName:         "opkgtun2",
		NDMSName:        "OpkgTun2",
		NDMSManaged:     true,
		ReleaseCheckURL: releaseURL,
		DetectPublicHost: func(_ context.Context) (ndms.DetectedHost, error) {
			return ndms.DetectedHost{
				PublicHost: "203.0.113.55",
				WANIP:      "203.0.113.55",
				Source:     "rci",
			}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	return srv, store, fd, ft
}

func TestAPIAuthPasswordLifecycle(t *testing.T) {
	srv, _, _, _ := newTestAPIServer(t, "")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Default mode: no password required.
	resp, err := http.Get(ts.URL + "/api/status")
	if err != nil {
		t.Fatalf("GET /api/status: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 without password, got %d", resp.StatusCode)
	}

	// 2. Set password.
	setBody, _ := json.Marshal(map[string]string{"new_password": "secret-panel-pw"})
	resp, err = http.Post(ts.URL+"/api/auth/password", "application/json", bytes.NewReader(setBody))
	if err != nil {
		t.Fatalf("POST /api/auth/password: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 setting password, got %d", resp.StatusCode)
	}

	// 3. Unauthenticated request now receives 401.
	resp, err = http.Get(ts.URL + "/api/status")
	if err != nil {
		t.Fatalf("GET /api/status unauth: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 when password is set, got %d", resp.StatusCode)
	}

	// 4. Wrong password rejected.
	badLogin, _ := json.Marshal(map[string]string{"password": "wrong"})
	resp, err = http.Post(ts.URL+"/api/auth/login", "application/json", bytes.NewReader(badLogin))
	if err != nil {
		t.Fatalf("POST /api/auth/login wrong: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on wrong password, got %d", resp.StatusCode)
	}

	// 5. Correct password grants session cookie and token.
	goodLogin, _ := json.Marshal(map[string]string{"password": "secret-panel-pw"})
	resp, err = http.Post(ts.URL+"/api/auth/login", "application/json", bytes.NewReader(goodLogin))
	if err != nil {
		t.Fatalf("POST /api/auth/login good: %v", err)
	}
	var loginRes struct {
		Authenticated bool   `json:"authenticated"`
		Token         string `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&loginRes)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !loginRes.Authenticated || loginRes.Token == "" {
		t.Fatalf("login failed: status=%d res=%+v", resp.StatusCode, loginRes)
	}

	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/status", nil)
	req.Header.Set("Authorization", "Bearer "+loginRes.Token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /api/status auth: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 with bearer token, got %d", resp.StatusCode)
	}

	// 6. Logout revokes token.
	logoutReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/auth/logout", nil)
	logoutReq.Header.Set("Authorization", "Bearer "+loginRes.Token)
	resp, err = http.DefaultClient.Do(logoutReq)
	if err != nil {
		t.Fatalf("POST /api/auth/logout: %v", err)
	}
	resp.Body.Close()

	req2, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/status", nil)
	req2.Header.Set("Authorization", "Bearer "+loginRes.Token)
	resp, err = http.DefaultClient.Do(req2)
	if err != nil {
		t.Fatalf("GET /api/status post-logout: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", resp.StatusCode)
	}
}

func TestAPIClientsCRUDAndURI(t *testing.T) {
	srv, _, _, _ := newTestAPIServer(t, "")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Create client.
	createPayload, _ := json.Marshal(map[string]any{
		"name": "Pixel-8",
		"host": "router.example.org",
		"mode": "turn",
	})
	resp, err := http.Post(ts.URL+"/api/clients", "application/json", bytes.NewReader(createPayload))
	if err != nil {
		t.Fatalf("POST /api/clients: %v", err)
	}
	var created clientDTO
	_ = json.NewDecoder(resp.Body).Decode(&created)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 Created, got %d", resp.StatusCode)
	}
	if created.ID == "" || !strings.HasPrefix(created.URI, "quictt://") {
		t.Fatalf("unexpected created client: %+v", created)
	}
	prof, err := protocol.DecodeURI(created.URI)
	if err != nil || prof.Host != "router.example.org" || prof.Mode != "turn" {
		t.Fatalf("decoded URI mismatch: err=%v prof=%+v", err, prof)
	}

	// Disable client.
	patchBody, _ := json.Marshal(map[string]bool{"disabled": true})
	patchReq, _ := http.NewRequest(http.MethodPatch, ts.URL+"/api/clients/"+created.ID, bytes.NewReader(patchBody))
	patchReq.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(patchReq)
	if err != nil {
		t.Fatalf("PATCH /api/clients: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on PATCH, got %d", resp.StatusCode)
	}

	// Fetch custom URI override.
	resp, err = http.Get(ts.URL + "/api/clients/" + created.ID + "/uri?host=203.0.113.10&mode=direct")
	if err != nil {
		t.Fatalf("GET uri: %v", err)
	}
	var uriRes struct {
		URI string `json:"uri"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&uriRes)
	resp.Body.Close()
	prof2, err := protocol.DecodeURI(uriRes.URI)
	if err != nil || prof2.Host != "203.0.113.10" || prof2.Mode != "direct" {
		t.Fatalf("URI override mismatch: err=%v prof=%+v", err, prof2)
	}

	// List clients verifies disabled flag persisted.
	resp, err = http.Get(ts.URL + "/api/clients")
	if err != nil {
		t.Fatalf("GET /api/clients: %v", err)
	}
	var listRes struct {
		Clients []clientDTO `json:"clients"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&listRes)
	resp.Body.Close()
	if len(listRes.Clients) != 1 || !listRes.Clients[0].Disabled {
		t.Fatalf("expected 1 disabled client, got %+v", listRes.Clients)
	}

	// Delete client.
	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/clients/"+created.ID, nil)
	resp, err = http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE /api/clients: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on DELETE, got %d", resp.StatusCode)
	}
}

func TestAPINetworkUpdateInvokesNDMSTagUpdater(t *testing.T) {
	srv, store, _, ft := newTestAPIServer(t, "")
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	payload, _ := json.Marshal(map[string]any{
		"public_host":   "vpn.example.org",
		"interface_tag": "QUICTT_CUSTOM",
		"mtu":           1300,
		"dns":           []string{"10.77.0.1", "1.1.1.1"},
		"listen_addr":   "0.0.0.0:56001",
		"web_ui_addr":   "0.0.0.0:2223",
	})
	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/network", bytes.NewReader(payload))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PUT /api/network: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on PUT /api/network, got %d", resp.StatusCode)
	}

	cfg := store.Config()
	if cfg.PublicHost != "vpn.example.org" || cfg.InterfaceTag != "QUICTT_CUSTOM" || cfg.MTU != 1300 || len(cfg.DNS) != 2 {
		t.Fatalf("config not updated properly: %+v", cfg)
	}
	ft.mu.Lock()
	defer ft.mu.Unlock()
	if ft.lastTag != "QUICTT_CUSTOM" || len(ft.calls) != 1 {
		t.Fatalf("expected live NDMS tag update call, got calls=%v", ft.calls)
	}

	// Test POST /api/network/detect applies detected public_host.
	detReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/network/detect", bytes.NewReader([]byte(`{"apply":true}`)))
	detReq.Header.Set("Content-Type", "application/json")
	detResp, err := http.DefaultClient.Do(detReq)
	if err != nil {
		t.Fatalf("POST /api/network/detect: %v", err)
	}
	var detRes struct {
		PublicHost string `json:"public_host"`
		Source     string `json:"source"`
		Applied    bool   `json:"applied"`
	}
	_ = json.NewDecoder(detResp.Body).Decode(&detRes)
	detResp.Body.Close()
	if detResp.StatusCode != http.StatusOK || !detRes.Applied || detRes.PublicHost != "203.0.113.55" {
		t.Fatalf("unexpected detect response: status=%d res=%+v", detResp.StatusCode, detRes)
	}
	if store.Config().PublicHost != "203.0.113.55" {
		t.Fatalf("expected store PublicHost=203.0.113.55, got %s", store.Config().PublicHost)
	}
}

func TestAPILogsUpdatesAndWebSocket(t *testing.T) {
	ghMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tag_name":"v0.3.0","html_url":"https://github.com/EndlessAstro/QUICTT/releases/tag/v0.3.0","published_at":"2026-12-05T00:00:00Z","body":"Release notes"}`))
	}))
	defer ghMock.Close()

	srv, _, _, _ := newTestAPIServer(t, ghMock.URL)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Check logs endpoint.
	resp, err := http.Get(ts.URL + "/api/logs")
	if err != nil {
		t.Fatalf("GET /api/logs: %v", err)
	}
	var logsRes struct {
		Lines []string `json:"lines"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&logsRes)
	resp.Body.Close()
	if len(logsRes.Lines) == 0 {
		t.Fatal("expected buffered initial log line")
	}

	// Check updates endpoint.
	resp, err = http.Get(ts.URL + "/api/updates")
	if err != nil {
		t.Fatalf("GET /api/updates: %v", err)
	}
	var updRes struct {
		CurrentVersion  string `json:"current_version"`
		LatestVersion   string `json:"latest_version"`
		UpdateAvailable bool   `json:"update_available"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&updRes)
	resp.Body.Close()
	if updRes.LatestVersion != "v0.3.0" || !updRes.UpdateAvailable {
		t.Fatalf("unexpected update check response: %+v", updRes)
	}

	// Check WebSocket telemetry and live log broadcast.
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/api/ws"
	wsConn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("Dial /api/ws: %v", err)
	}
	defer wsConn.Close()

	_ = wsConn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var firstMsg map[string]any
	if err := wsConn.ReadJSON(&firstMsg); err != nil {
		t.Fatalf("ReadJSON initial telemetry: %v", err)
	}
	if firstMsg["type"] != "telemetry" {
		t.Fatalf("expected initial telemetry frame, got %v", firstMsg)
	}

	srv.logs.Append("[TEST] live websocket log entry")
	_ = wsConn.SetReadDeadline(time.Now().Add(3 * time.Second))
	sawLog := false
	for i := 0; i < 4; i++ {
		var msg map[string]any
		if err := wsConn.ReadJSON(&msg); err != nil {
			break
		}
		if msg["type"] == "log" && strings.Contains(msg["line"].(string), "live websocket log entry") {
			sawLog = true
			break
		}
	}
	if !sawLog {
		t.Fatal("did not receive live log frame over WebSocket")
	}
}

func TestVerifySHA256FromSumsAndArchSuffix(t *testing.T) {
	if got := entwareArchSuffix("arm64"); got != "_aarch64-3.10.ipk" {
		t.Fatalf("unexpected arm64 suffix: %s", got)
	}
	tmp := filepath.Join(t.TempDir(), "quictt_0.2.1_aarch64-3.10.ipk")
	content := []byte("sample-ipk-payload")
	if err := os.WriteFile(tmp, content, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	sum := sha256.Sum256(content)
	sumsTxt := hex.EncodeToString(sum[:]) + "  quictt_0.2.1_aarch64-3.10.ipk\n"
	if err := verifySHA256FromSums(tmp, "quictt_0.2.1_aarch64-3.10.ipk", sumsTxt); err != nil {
		t.Fatalf("verifySHA256FromSums valid failed: %v", err)
	}
	if err := verifySHA256FromSums(tmp, "quictt_0.2.1_aarch64-3.10.ipk", "000000  quictt_0.2.1_aarch64-3.10.ipk\n"); err == nil {
		t.Fatal("expected checksum mismatch error")
	}
}
