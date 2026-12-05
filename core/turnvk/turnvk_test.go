package turnvk

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type fixture struct {
	mu           sync.Mutex
	requests     []string
	forms        []map[string]string
	counter      int
	captcha      bool
	flood        bool
	badLinks     map[string]bool
	captchaLinks map[string]bool
	lastForm     map[string]string
	lastPath     string
}

func (f *fixture) next() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.counter++
	return f.counter
}

func (f *fixture) record(path string, form map[string]string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, path+"|"+form["method"])
	f.forms = append(f.forms, form)
	f.lastForm = form
	f.lastPath = path
}

func (f *fixture) combinedLink() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, form := range f.forms {
		if link := form["link"]; link != "" {
			return link
		}
	}
	return ""
}

func (f *fixture) snapshot() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}

func (f *fixture) links() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, 0, len(f.forms))
	for _, form := range f.forms {
		if link := form["link"]; link != "" {
			out = append(out, link)
		}
	}
	return out
}

func (f *fixture) linkFailure(link string) (bad, captcha bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for marker := range f.badLinks {
		if strings.Contains(link, marker) {
			bad = true
			break
		}
	}
	for marker := range f.captchaLinks {
		if strings.Contains(link, marker) {
			return true, true
		}
	}
	return bad, false
}

func newFixtureServer(t *testing.T, f *fixture) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("parse form: %v", err)
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		form := make(map[string]string, len(r.Form))
		for key := range r.Form {
			form[key] = r.Form.Get(key)
		}
		f.record(r.URL.Path, form)
		w.Header().Set("Content-Type", "application/json")

		switch {
		case strings.HasSuffix(r.URL.Path, "/method/messages.getCallToken"):
			if form["access_token"] != "user-token" {
				_, _ = w.Write([]byte(`{"error":{"error_code":5,"error_msg":"auth failed"}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"response": map[string]any{
					"token":        "call-token",
					"api_base_url": "http://" + r.Host + "/fb.do",
				},
			})
		case strings.HasSuffix(r.URL.Path, "/method/auth.getAnonymToken"):
			if bad, captcha := f.linkFailure(form["link"]); bad {
				if captcha {
					_, _ = w.Write([]byte(`{"error":{"error_code":14,"error_msg":"Captcha needed"}}`))
				} else {
					_, _ = w.Write([]byte(`{"error":{"error_code":15,"error_msg":"Call unavailable"}}`))
				}
				return
			}
			if f.captcha {
				_, _ = w.Write([]byte(`{"error":{"error_code":14,"error_msg":"Captcha needed","redirect_uri":"https://vk.example/captcha","captcha_sid":"sid"}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"token": "anon-token"}})
		case strings.HasSuffix(r.URL.Path, "/method/messages.getCallPreview"):
			_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"user_id": 4242, "secret": "preview-secret"}})
		case strings.HasSuffix(r.URL.Path, "/method/messages.getAnonymCallToken"):
			if f.flood {
				_, _ = w.Write([]byte(`{"error":{"error_code":9,"error_msg":"Flood control"}}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"response": map[string]any{"token": "ok-anon-token"}})
		case r.URL.Path == "/fb.do":
			switch form["method"] {
			case "auth.anonymLogin":
				_ = json.NewEncoder(w).Encode(map[string]any{"session_key": "session-" + form["device_id"]})
			case "vchat.startConversation":
				_ = json.NewEncoder(w).Encode(map[string]any{"join_link": "https://vk.com/call/join/createdHash42"})
			case "vchat.joinConversationByLink":
				writeTurn(w, f.next())
			case "vchat.getConversationParams":
				writeTurn(w, f.next())
			default:
				_, _ = w.Write([]byte(`{"error":{"error_code":3,"error_msg":"unknown method"}}`))
			}
		default:
			http.NotFound(w, r)
		}
	}))
}

func writeTurn(w http.ResponseWriter, n int) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"turn_server": map[string]any{
			"username":   "user-" + itoa(n),
			"credential": "pass-" + itoa(n),
			"urls": []string{
				"turn:203.0.113.10:3478?transport=udp",
				"turn:203.0.113.10:3478?transport=tcp",
				"turns:203.0.113.11:5349",
				"turn:203.0.113.12:3478",
			},
			"lifetime": 3600,
		},
	})
}

func itoa(n int) string {
	return strconv.Itoa(n)
}

func TestTokenFlowIssuesIndependentCredentialsPerStream(t *testing.T) {
	f := &fixture{}
	srv := newFixtureServer(t, f)
	defer srv.Close()

	p, err := New(Config{
		AccessToken:       "user-token",
		VKAPIBase:         srv.URL,
		OKAPIBase:         srv.URL,
		AllowInsecureHTTP: true,
		MinSpacing:        time.Millisecond,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	creds1, err := p.GetCredentialsForStream(t.Context(), 1)
	if err != nil {
		t.Fatalf("stream 1: %v", err)
	}
	creds2, err := p.GetCredentialsForStream(t.Context(), 2)
	if err != nil {
		t.Fatalf("stream 2: %v", err)
	}

	if creds1.Username == creds2.Username {
		t.Fatalf("expected independent usernames, got %q twice", creds1.Username)
	}
	if creds1.Username == "" || creds1.Password == "" {
		t.Fatalf("empty credentials: %+v", creds1)
	}
	wantURLs := []string{"203.0.113.10:3478", "203.0.113.11:5349", "203.0.113.12:3478"}
	if len(creds1.URLs) != len(wantURLs) {
		t.Fatalf("URLs = %v, want %v", creds1.URLs, wantURLs)
	}
	for i, want := range wantURLs {
		if creds1.URLs[i] != want {
			t.Fatalf("URLs[%d] = %q, want %q", i, creds1.URLs[i], want)
		}
	}
	if ttl := time.Until(creds1.ExpiresAt); ttl < 50*time.Minute || ttl > 61*time.Minute {
		t.Fatalf("ExpiresAt = %v, want ~1h", creds1.ExpiresAt)
	}
	if len(creds1.URLs) > 0 && strings.Contains(creds1.URLs[0], "turn:") {
		t.Fatalf("URLs must be host:port, got %v", creds1.URLs)
	}

	requests := f.snapshot()
	if !containsRequest(requests, "vchat.startConversation") {
		t.Fatalf("call was not created: %v", requests)
	}
	if countRequest(requests, "vchat.getConversationParams") != 2 {
		t.Fatalf("expected 2 credential requests, got %v", requests)
	}
}

func TestHashFlowUsesJoinLink(t *testing.T) {
	f := &fixture{}
	srv := newFixtureServer(t, f)
	defer srv.Close()

	p, err := New(Config{
		CallLink:          "https://vk.com/call/join/abcDEF123?from=share",
		VKMeBase:          srv.URL,
		OKAPIBase:         srv.URL,
		AllowInsecureHTTP: true,
		MinSpacing:        time.Millisecond,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	creds, err := p.GetCredentials(t.Context())
	if err != nil {
		t.Fatalf("GetCredentials: %v", err)
	}
	if creds.Username == "" || len(creds.URLs) == 0 {
		t.Fatalf("empty credentials: %+v", creds)
	}
	f.mu.Lock()
	join := f.lastForm["joinLink"]
	f.mu.Unlock()
	link := f.combinedLink()
	if join != "abcDEF123" {
		t.Fatalf("joinLink = %q, want hash", join)
	}
	if link != "https://vk.ru/call/join/abcDEF123" {
		t.Fatalf("link = %q", link)
	}
}

func TestMultipleHashLinksRotateAndFallBack(t *testing.T) {
	f := &fixture{badLinks: map[string]bool{"deadHashA": true}}
	srv := newFixtureServer(t, f)
	defer srv.Close()

	p, err := New(Config{
		CallLink:          "https://vk.com/call/join/deadHashA\nliveHashB,https://vk.com/call/join/liveHashC",
		VKMeBase:          srv.URL,
		OKAPIBase:         srv.URL,
		AllowInsecureHTTP: true,
		MinSpacing:        time.Millisecond,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if len(p.hashes) != 3 {
		t.Fatalf("hashes = %v, want 3 unique links", p.hashes)
	}

	first, err := p.GetCredentialsForStream(t.Context(), 1)
	if err != nil {
		t.Fatalf("stream 1: %v", err)
	}
	second, err := p.GetCredentialsForStream(t.Context(), 2)
	if err != nil {
		t.Fatalf("stream 2: %v", err)
	}
	third, err := p.GetCredentialsForStream(t.Context(), 3)
	if err != nil {
		t.Fatalf("stream 3: %v", err)
	}
	if first.Username == "" || second.Username == "" || third.Username == "" {
		t.Fatalf("empty credentials: %+v %+v %+v", first, second, third)
	}
	if first.Username == second.Username || second.Username == third.Username {
		t.Fatalf("credentials must be independent per stream")
	}

	links := f.links()
	if countSubstring(links, "deadHashA") != 1 {
		t.Fatalf("dead link must be tried once then cooled down, links=%v", links)
	}
	if countSubstring(links, "liveHashB") == 0 || countSubstring(links, "liveHashC") == 0 {
		t.Fatalf("healthy links were not used: %v", links)
	}
}

func TestCaptchaLinkIsSkippedForTheNextHash(t *testing.T) {
	f := &fixture{captchaLinks: map[string]bool{"captchaHashA": true}}
	srv := newFixtureServer(t, f)
	defer srv.Close()

	p, err := New(Config{
		CallLinks:         []string{"captchaHashA", "healthyHashB"},
		VKMeBase:          srv.URL,
		OKAPIBase:         srv.URL,
		AllowInsecureHTTP: true,
		MinSpacing:        time.Millisecond,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	creds, err := p.GetCredentialsForStream(t.Context(), 1)
	if err != nil {
		t.Fatalf("captcha on one call must not break the pool: %v", err)
	}
	if creds.Username == "" {
		t.Fatal("empty credentials")
	}
	if got := countSubstring(f.links(), "captchaHashA"); got != 1 {
		t.Fatalf("captcha call used %d times, want 1: %v", got, f.links())
	}
	// The captcha-protected call stays in cooldown for the next stream.
	if _, err := p.GetCredentialsForStream(t.Context(), 2); err != nil {
		t.Fatalf("stream 2: %v", err)
	}
	if got := countSubstring(f.links(), "captchaHashA"); got != 1 {
		t.Fatalf("cooling captcha call was retried: %v", f.links())
	}
}

func TestAllHashLinksFailingDoesNotLeakHashes(t *testing.T) {
	const hashA = "deadSecretHashA"
	const hashB = "deadSecretHashB"
	f := &fixture{badLinks: map[string]bool{hashA: true, hashB: true}}
	srv := newFixtureServer(t, f)
	defer srv.Close()

	p, err := New(Config{
		CallLink:          hashA + "\n" + hashB,
		VKMeBase:          srv.URL,
		OKAPIBase:         srv.URL,
		AllowInsecureHTTP: true,
		MinSpacing:        time.Millisecond,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	_, err = p.GetCredentials(t.Context())
	if err == nil {
		t.Fatal("expected error when every call link is dead")
	}
	if strings.Contains(err.Error(), hashA) || strings.Contains(err.Error(), hashB) {
		t.Fatalf("error leaks a call hash: %v", err)
	}
	if got := countSubstring(f.links(), hashA); got != 1 {
		t.Fatalf("hash A calls = %d, want 1", got)
	}
	if got := countSubstring(f.links(), hashB); got != 1 {
		t.Fatalf("hash B calls = %d, want 1", got)
	}
}

func TestCaptchaIsReportedWithoutSolving(t *testing.T) {
	f := &fixture{captcha: true}
	srv := newFixtureServer(t, f)
	defer srv.Close()

	p, err := New(Config{
		CallLink:          "abcDEF123",
		VKMeBase:          srv.URL,
		OKAPIBase:         srv.URL,
		AllowInsecureHTTP: true,
		MinSpacing:        time.Millisecond,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	_, err = p.GetCredentials(t.Context())
	if err == nil {
		t.Fatal("expected captcha error")
	}
	if !IsCaptcha(err) {
		t.Fatalf("IsCaptcha(%v) = false", err)
	}
	if strings.Contains(err.Error(), "redirect_uri") {
		t.Fatalf("error leaks raw API payload: %v", err)
	}
}

func TestFloodErrorIsTyped(t *testing.T) {
	f := &fixture{flood: true}
	srv := newFixtureServer(t, f)
	defer srv.Close()

	p, err := New(Config{
		CallLink:          "abcDEF123",
		VKMeBase:          srv.URL,
		OKAPIBase:         srv.URL,
		AllowInsecureHTTP: true,
		MinSpacing:        time.Millisecond,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	_, err = p.GetCredentials(t.Context())
	if err == nil || !IsFlood(err) {
		t.Fatalf("expected flood error, got %v", err)
	}
}

func TestNormalizeCallLink(t *testing.T) {
	cases := map[string]string{
		"abcDEF123":                                    "abcDEF123",
		"https://vk.com/call/join/abcDEF123":           "abcDEF123",
		"https://vk.ru/call/join/abcDEF123/":           "abcDEF123",
		"https://m.vk.com/call/join/abcDEF123?from=qr": "abcDEF123",
		"  https://vk.com/call/join/abcDEF123#frag  ":  "abcDEF123",
	}
	for input, want := range cases {
		got, err := NormalizeCallLink(input)
		if err != nil {
			t.Fatalf("%q: %v", input, err)
		}
		if got != want {
			t.Fatalf("%q -> %q, want %q", input, got, want)
		}
	}
	for _, bad := range []string{"", "   ", "https://example.com/foo", "https://vk.com/call/join/", "hash with spaces"} {
		if _, err := NormalizeCallLink(bad); err == nil {
			t.Fatalf("%q: expected error", bad)
		}
	}
}

func TestValidateAPIBase(t *testing.T) {
	valid := []string{
		"https://calls.okcdn.ru/fb.do",
		"https://api.vk.com/method",
		"https://sub.okcdn.ru/x",
	}
	for _, raw := range valid {
		if err := validateAPIBase(raw, false); err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
	}
	invalid := []string{
		"http://calls.okcdn.ru/fb.do",
		"https://evil.example/fb.do",
		"https://user:pass@calls.okcdn.ru/fb.do",
		"",
	}
	for _, raw := range invalid {
		if err := validateAPIBase(raw, false); err == nil {
			t.Fatalf("%q: expected error", raw)
		}
	}
	if err := validateAPIBase("http://127.0.0.1:1234/fb.do", true); err != nil {
		t.Fatalf("insecure test endpoint rejected: %v", err)
	}
}

func TestConcurrentStreamsAreSerializedAndDistinct(t *testing.T) {
	f := &fixture{}
	srv := newFixtureServer(t, f)
	defer srv.Close()

	p, err := New(Config{
		AccessToken:       "user-token",
		VKAPIBase:         srv.URL,
		OKAPIBase:         srv.URL,
		AllowInsecureHTTP: true,
		MinSpacing:        time.Millisecond,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	const streams = 6
	var wg sync.WaitGroup
	results := make([]string, streams)
	errs := make([]error, streams)
	for i := 0; i < streams; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			creds, err := p.GetCredentialsForStream(context.Background(), idx+1)
			results[idx] = creds.Username
			errs[idx] = err
		}(i)
	}
	wg.Wait()
	seen := make(map[string]struct{}, streams)
	for i, err := range errs {
		if err != nil {
			t.Fatalf("stream %d: %v", i+1, err)
		}
		if _, dup := seen[results[i]]; dup {
			t.Fatalf("duplicate username %q", results[i])
		}
		seen[results[i]] = struct{}{}
	}
}

type failingTransport struct{}

func (failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("dial tcp: connection refused")
}

func TestTransportErrorDoesNotLeakCallLink(t *testing.T) {
	const hash = "secretCallHash123"
	p, err := New(Config{
		CallLink:   hash,
		HTTPClient: &http.Client{Transport: failingTransport{}},
		MinSpacing: time.Millisecond,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := p.GetCredentials(context.Background()); err == nil {
		t.Fatal("expected transport error")
	} else if strings.Contains(err.Error(), hash) {
		t.Fatalf("error leaks the VK call link: %v", err)
	}
}

func TestFloodBackoffDoublesAndResets(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	p, err := New(Config{CallLink: "abcDEF123", Now: func() time.Time { return now }, MinSpacing: time.Millisecond})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	p.noteFlood()
	if got := p.floodAt.Sub(now); got != 2*time.Second {
		t.Fatalf("first backoff = %v, want 2s", got)
	}
	p.noteFlood()
	if got := p.floodAt.Sub(now); got != 4*time.Second {
		t.Fatalf("second backoff = %v, want 4s", got)
	}
	for i := 0; i < 10; i++ {
		p.noteFlood()
	}
	if p.floodFor != time.Minute {
		t.Fatalf("backoff cap = %v, want 1m", p.floodFor)
	}
	p.noteSuccess()
	if p.floodFor != 0 || !p.floodAt.IsZero() {
		t.Fatal("noteSuccess must reset the backoff")
	}
}

func containsRequest(requests []string, method string) bool {
	return countRequest(requests, method) > 0
}

func countRequest(requests []string, method string) int {
	n := 0
	for _, r := range requests {
		if strings.HasSuffix(r, "|"+method) {
			n++
		}
	}
	return n
}

func countSubstring(values []string, needle string) int {
	n := 0
	for _, value := range values {
		if strings.Contains(value, needle) {
			n++
		}
	}
	return n
}
