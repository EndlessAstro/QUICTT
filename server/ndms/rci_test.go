package ndms

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRCIAllocatesFirstFreeSlotSkippingAWGManager(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/show/interface" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"GigabitEthernet0": map[string]any{"description": "WAN"},
				"OpkgTun0":         map[string]any{"description": "AWGM WG"},
				"OpkgTun1":         map[string]any{"description": "awgm policy-tun"},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	cli := NewClient(srv.URL)
	spec, err := cli.DetectAndAllocate(context.Background(), "QUICTT", -1)
	if err != nil {
		t.Fatalf("DetectAndAllocate: %v", err)
	}
	if spec.Index != 2 || spec.NDMSName != "OpkgTun2" || spec.KernelName != "opkgtun2" || spec.Tag != "QUICTT" {
		t.Fatalf("unexpected allocated spec: %+v", spec)
	}
}

func TestRCIReusesExistingSlotWithMatchingTag(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"OpkgTun0": map[string]any{"description": "AWGM WG"},
			"OpkgTun3": map[string]any{"description": "QUICTT"},
		})
	}))
	defer srv.Close()

	cli := NewClient(srv.URL)
	spec, err := cli.DetectAndAllocate(context.Background(), "QUICTT", -1)
	if err != nil {
		t.Fatalf("DetectAndAllocate: %v", err)
	}
	if spec.Index != 3 || spec.NDMSName != "OpkgTun3" || spec.KernelName != "opkgtun3" {
		t.Fatalf("expected reuse of OpkgTun3, got %+v", spec)
	}
}

func TestRCIActivateSendsOrderedNestedSchemaAndChecksErrors(t *testing.T) {
	var posts []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/show/interface" {
			_ = json.NewEncoder(w).Encode(map[string]any{})
			return
		}
		if r.Method == http.MethodPost {
			raw, _ := io.ReadAll(r.Body)
			posts = append(posts, string(raw))
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"status":[{"status":"ok"}]}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	cli := NewClient(srv.URL)
	err := cli.Activate(context.Background(), OpkgTunSpec{
		Index:      2,
		NDMSName:   "OpkgTun2",
		KernelName: "opkgtun2",
		Tag:        "QUICTT",
		Address:    "10.77.0.1",
		Mask:       "255.255.255.0",
		MTU:        1280,
	})
	if err != nil {
		t.Fatalf("Activate: %v", err)
	}

	if len(posts) != 3 {
		t.Fatalf("expected 3 RCI POSTs (create, configure, save), got %d: %v", len(posts), posts)
	}
	if !strings.Contains(posts[0], `"OpkgTun2":{}`) {
		t.Fatalf("step 0 should create OpkgTun2: %s", posts[0])
	}
	if !strings.Contains(posts[1], `"OpkgTun2"`) ||
		!strings.Contains(posts[1], `"description":"QUICTT"`) ||
		!strings.Contains(posts[1], `"security-level":{"private":true}`) ||
		!strings.Contains(posts[1], `"pmtu":true`) ||
		!strings.Contains(posts[1], `"mtu":1280`) ||
		!strings.Contains(posts[1], `"10.77.0.1"`) ||
		!strings.Contains(posts[1], `"up":true`) {
		t.Fatalf("step 1 config missing expected NDMS schema fields: %s", posts[1])
	}
	if !strings.Contains(posts[2], `"save"`) {
		t.Fatalf("step 2 should save configuration: %s", posts[2])
	}
}

func TestRCIActivateDetectsHTTP200JSONError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/show/interface" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"OpkgTun2": map[string]any{"description": "QUICTT"},
			})
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":[{"status":"error","message":"command failed","ident":"Network::Interface::Ip"}]}`))
	}))
	defer srv.Close()

	cli := NewClient(srv.URL)
	err := cli.Activate(context.Background(), OpkgTunSpec{
		Index:    2,
		NDMSName: "OpkgTun2",
		Tag:      "QUICTT",
		Address:  "10.77.0.1",
		Mask:     "255.255.255.0",
	})
	if err == nil || !strings.Contains(err.Error(), "command failed") {
		t.Fatalf("expected RCI error from HTTP 200 JSON body, got %v", err)
	}
}

func TestRCIReturnsErrNotNDMSOnUnreachableEndpoint(t *testing.T) {
	// Closed test server simulates non-NDMS Linux VPS environment.
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()

	cli := NewClient(url)
	_, err := cli.DetectAndAllocate(context.Background(), "QUICTT", -1)
	if !errors.Is(err, ErrNotNDMS) {
		t.Fatalf("expected ErrNotNDMS, got %v", err)
	}
}
