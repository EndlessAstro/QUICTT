package turnvk

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

type teamsFixture struct {
	mu      sync.Mutex
	guests  int
	calls   int
	paths   []string
	failMsg string
}

func (f *teamsFixture) post(_ context.Context, endpoint, _ string, body string, _ map[string]string) (map[string]any, string, error) {
	f.mu.Lock()
	f.paths = append(f.paths, endpoint)
	f.mu.Unlock()

	if f.failMsg != "" && strings.HasSuffix(endpoint, "/rapi/auth/guest") {
		return map[string]any{
			"error_code": 14.0,
			"error_msg":  f.failMsg,
			"token":      "secret-token-value",
		}, "", nil
	}

	switch {
	case strings.HasSuffix(endpoint, "/rapi/auth/guest"):
		f.mu.Lock()
		f.guests++
		f.mu.Unlock()
		return map[string]any{"results": map[string]any{
			"token": "guest-token",
			"sn":    "guest-sn@guest",
		}}, "", nil
	case strings.HasSuffix(endpoint, "/wim/aim/startSession"):
		return map[string]any{"aimsid": "aimsid-1"}, "", nil
	case strings.HasSuffix(endpoint, "/rapi/okcalls/getAuthToken"):
		return map[string]any{"results": map[string]any{"token": "auth-token-1"}}, "", nil
	case strings.HasSuffix(endpoint, "/fb.do"):
		if strings.Contains(body, "auth.anonymLogin") {
			return map[string]any{"session_key": "session-key-1"}, "", nil
		}
		if strings.Contains(body, "vchat.startConversation") {
			f.mu.Lock()
			f.calls++
			n := f.calls
			f.mu.Unlock()
			return map[string]any{
				"join_link": fmt.Sprintf("joinHash%d", n),
				"turn_server": map[string]any{
					"username":   fmt.Sprintf("1700003600:stream-%d", n),
					"credential": fmt.Sprintf("pass-%d", n),
					"urls":       []any{"turn:203.0.113.10:3478?transport=udp", "turns:203.0.113.11:5349"},
				},
			}, "", nil
		}
	}
	return nil, "", fmt.Errorf("unexpected endpoint %s", endpoint)
}

func newTeamsProvider(t *testing.T, f *teamsFixture) *Provider {
	t.Helper()
	p, err := New(Config{
		Teams:       true,
		TeamsBase:   "https://teams.test/api/v149",
		TeamsOKBase: "https://ok.test/fb.do",
		Now:         func() time.Time { return time.Unix(1700000000, 0) },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	p.teamsPost = f.post
	return p
}

func TestTeamsMarkerSelectsTeamsMode(t *testing.T) {
	p, err := New(Config{CallLink: VKTeamsMarker})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if !p.teams {
		t.Fatal("VKTeamsMarker must enable the teams flow")
	}
	if len(p.hashes) != 0 {
		t.Fatalf("teams mode must not collect call hashes: %v", p.hashes)
	}
}

func TestTeamsFlowCachesPerGuestGroup(t *testing.T) {
	f := &teamsFixture{}
	p := newTeamsProvider(t, f)

	first, err := p.GetCredentialsForStream(t.Context(), 1)
	if err != nil {
		t.Fatalf("stream 1: %v", err)
	}
	if first.Username == "" || len(first.URLs) != 2 {
		t.Fatalf("bad credentials: %+v", first)
	}
	if first.URLs[0] != "203.0.113.10:3478" || first.URLs[1] != "203.0.113.11:5349" {
		t.Fatalf("URLs were not normalized: %v", first.URLs)
	}
	if ttl := first.ExpiresAt.Sub(time.Unix(1700000000, 0)); ttl <= 0 || ttl > time.Hour {
		t.Fatalf("unexpected expiry delta: %v", ttl)
	}

	// Streams 1..9 share one guest/call.
	for stream := 2; stream <= teamsStreamsPerGuest; stream++ {
		creds, err := p.GetCredentialsForStream(t.Context(), stream)
		if err != nil {
			t.Fatalf("stream %d: %v", stream, err)
		}
		if creds.Username != first.Username {
			t.Fatalf("stream %d got a new guest: %q != %q", stream, creds.Username, first.Username)
		}
	}
	if f.guests != 1 || f.calls != 1 {
		t.Fatalf("guest/call = %d/%d, want 1/1", f.guests, f.calls)
	}

	// Stream 10 belongs to the next group and must mint a new guest/call.
	next, err := p.GetCredentialsForStream(t.Context(), teamsStreamsPerGuest+1)
	if err != nil {
		t.Fatalf("stream %d: %v", teamsStreamsPerGuest+1, err)
	}
	if next.Username == first.Username {
		t.Fatal("expected a fresh guest for the next group")
	}
	if f.guests != 2 || f.calls != 2 {
		t.Fatalf("guest/call = %d/%d, want 2/2", f.guests, f.calls)
	}
}

func TestTeamsErrorDoesNotLeakSecrets(t *testing.T) {
	f := &teamsFixture{failMsg: "rate limit exceeded"}
	p := newTeamsProvider(t, f)

	_, err := p.GetCredentialsForStream(t.Context(), 1)
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "secret-token-value") {
		t.Fatalf("error leaks a token: %v", err)
	}
	if !strings.Contains(err.Error(), "rate limit") {
		t.Fatalf("error lost the rate-limit reason: %v", err)
	}
	if !isTeamsRateLimit(err) {
		t.Fatalf("rate limit was not classified: %v", err)
	}
}

func TestHashModeFallsBackToTeamsWhenAnonymousDisabled(t *testing.T) {
	f := &teamsFixture{}
	p, err := New(Config{
		CallLink: "abc123def",
		Now:      func() time.Time { return time.Unix(1700000000, 0) },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	p.teamsPost = f.post
	p.markAnonymousDisabled()

	creds, err := p.GetCredentialsForStream(t.Context(), 1)
	if err != nil {
		t.Fatalf("fallback: %v", err)
	}
	if creds.Username == "" || len(creds.URLs) == 0 {
		t.Fatalf("empty credentials: %+v", creds)
	}
	if f.calls != 1 {
		t.Fatalf("expected one VK Teams call, got %d", f.calls)
	}
	if len(f.paths) == 0 || !strings.Contains(f.paths[0], "/rapi/auth/guest") {
		t.Fatalf("hash flow was not skipped: %v", f.paths)
	}
}

func TestAnonymousDisabledDetection(t *testing.T) {
	if !isAnonymousCallsDisabled(&APIError{Method: "/method/messages.getCallPreview", Code: 960, Message: "Call requires auth: anonymous calls are disabled"}) {
		t.Fatal("typed error 960 was not detected")
	}
	wrapped := fmt.Errorf("turnvk: VK-ссылка #1: %w", &APIError{Method: "x", Code: 960})
	if !isAnonymousCallsDisabled(wrapped) {
		t.Fatal("wrapped error 960 was not detected")
	}
	if isAnonymousCallsDisabled(errors.New("some other failure")) {
		t.Fatal("unrelated error must not trigger the fallback")
	}
}

func TestMintTeamsCallReturnsJoinHash(t *testing.T) {
	f := &teamsFixture{}
	creds, join, err := mintTeams(
		t.Context(),
		f.post,
		func() time.Time { return time.Unix(1700000000, 0) },
		"https://teams.test/api/v149",
		"https://ok.test/fb.do",
	)
	if err != nil {
		t.Fatalf("mintTeams: %v", err)
	}
	if join != "joinHash1" {
		t.Fatalf("join = %q", join)
	}
	if creds.Username == "" || creds.Password == "" {
		t.Fatalf("empty credentials: %+v", creds)
	}
	if _, err := NormalizeCallLink(join); err != nil {
		t.Fatalf("join hash is not a valid call link: %v", err)
	}
}
