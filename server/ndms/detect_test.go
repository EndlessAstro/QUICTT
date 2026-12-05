package ndms

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDetectPublicHostFromRCIAndHTTPFallback(t *testing.T) {
	rciMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/show/interface":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"Bridge0": {"address":"192.168.1.1","defaultgw":false},
				"ISP": {"address":"203.0.113.42","defaultgw":true,"global":true}
			}`))
		case "/show/sc/ip/http":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"domain":"myrouter.example.org"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer rciMock.Close()

	res, err := DetectPublicHostWithEndpoints(context.Background(), NewClient(rciMock.URL), nil, nil)
	if err != nil {
		t.Fatalf("DetectPublicHostWithEndpoints RCI: %v", err)
	}
	if res.WANIP != "203.0.113.42" || res.DDNSDomain != "myrouter.example.org" || res.PublicHost != "myrouter.example.org" {
		t.Fatalf("unexpected RCI detection result: %+v", res)
	}

	// Fallback to HTTP IP echo when RCI returns CGNAT or is unavailable.
	echoMock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("203.0.113.99\n"))
	}))
	defer echoMock.Close()

	res2, err := DetectPublicHostWithEndpoints(context.Background(), nil, nil, []string{echoMock.URL})
	if err != nil {
		t.Fatalf("DetectPublicHostWithEndpoints fallback: %v", err)
	}
	if res2.PublicHost != "203.0.113.99" || res2.Source != "http_echo" {
		t.Fatalf("unexpected HTTP fallback result: %+v", res2)
	}
}
