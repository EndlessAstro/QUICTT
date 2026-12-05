package ndms

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

var defaultIPEchoEndpoints = []string{
	"https://api.ipify.org",
	"https://ifconfig.me/ip",
	"https://icanhazip.com",
}

// DetectedHost holds the best external address detected for client quictt:// links.
type DetectedHost struct {
	PublicHost string `json:"public_host"`
	WANIP      string `json:"wan_ip,omitempty"`
	DDNSDomain string `json:"ddns_domain,omitempty"`
	Source     string `json:"source"`
}

type rciDetailedIface struct {
	Address   string `json:"address"`
	Connected string `json:"connected"`
	DefaultGW bool   `json:"defaultgw"`
	Global    bool   `json:"global"`
}

// DetectPublicHost auto-discovers the router's public IPv4 or DDNS domain using local RCI first,
// then external HTTPS IP echo services as a fallback for VPS / behind-NAT setups.
func DetectPublicHost(ctx context.Context, rci *Client, httpClient *http.Client) (DetectedHost, error) {
	return DetectPublicHostWithEndpoints(ctx, rci, httpClient, defaultIPEchoEndpoints)
}

// DetectPublicHostWithEndpoints is the testable variant accepting custom IP echo URLs.
func DetectPublicHostWithEndpoints(ctx context.Context, rci *Client, httpClient *http.Client, echoURLs []string) (DetectedHost, error) {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 3 * time.Second}
	}
	var result DetectedHost

	if rci != nil {
		if ddns := rci.detectDDNS(ctx); ddns != "" {
			result.DDNSDomain = ddns
		}
		if wanIP := rci.detectWANIP(ctx); wanIP != "" {
			result.WANIP = wanIP
			result.Source = "rci"
		}
	}

	if result.WANIP == "" {
		for _, endpoint := range echoURLs {
			reqCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			ip := fetchPublicIPFromURL(reqCtx, httpClient, endpoint)
			cancel()
			if ip != "" {
				result.WANIP = ip
				result.Source = "http_echo"
				break
			}
		}
	}

	switch {
	case result.DDNSDomain != "":
		result.PublicHost = result.DDNSDomain
		if result.Source == "" {
			result.Source = "rci_ddns"
		}
	case result.WANIP != "":
		result.PublicHost = result.WANIP
	default:
		return DetectedHost{}, errors.New("ndms: unable to detect public IP or DDNS domain")
	}
	return result, nil
}

func (c *Client) detectWANIP(ctx context.Context) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/show/interface", nil)
	if err != nil {
		return ""
	}
	resp, err := c.httpClient().Do(req)
	if err != nil || resp.StatusCode >= 400 {
		if resp != nil {
			resp.Body.Close()
		}
		return ""
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return ""
	}

	var ifaces map[string]rciDetailedIface
	if err := json.Unmarshal(body, &ifaces); err != nil {
		return ""
	}

	// Prefer interfaces marked defaultgw or global with a public IPv4 address.
	fallbackPublic := ""
	for _, info := range ifaces {
		ip := parsePublicIPv4(info.Address)
		if ip == "" {
			continue
		}
		if info.DefaultGW || info.Global {
			return ip
		}
		if fallbackPublic == "" {
			fallbackPublic = ip
		}
	}
	return fallbackPublic
}

func (c *Client) detectDDNS(ctx context.Context) string {
	for _, path := range []string{"/show/sc/ip/http", "/show/cloud"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+path, nil)
		if err != nil {
			continue
		}
		resp, err := c.httpClient().Do(req)
		if err != nil {
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
		resp.Body.Close()
		if resp.StatusCode >= 400 || readErr != nil {
			continue
		}
		var flat map[string]any
		if err := json.Unmarshal(body, &flat); err != nil {
			continue
		}
		for _, key := range []string{"domain", "fqdn", "host"} {
			if raw, ok := flat[key].(string); ok {
				cand := strings.TrimSpace(raw)
				if strings.Contains(cand, ".") && net.ParseIP(cand) == nil {
					return cand
				}
			}
		}
	}
	return ""
}

func fetchPublicIPFromURL(ctx context.Context, client *http.Client, endpoint string) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return ""
	}
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return ""
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 128))
	if err != nil {
		return ""
	}
	return parsePublicIPv4(strings.TrimSpace(string(raw)))
}

func parsePublicIPv4(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.IndexByte(s, '/'); idx > 0 {
		s = s[:idx]
	}
	ip := net.ParseIP(s)
	if ip == nil {
		return ""
	}
	v4 := ip.To4()
	if v4 == nil || v4.IsLoopback() || v4.IsPrivate() || v4.IsLinkLocalUnicast() || v4.IsMulticast() {
		return ""
	}
	// Exclude CGNAT 100.64.0.0/10
	if v4[0] == 100 && v4[1] >= 64 && v4[1] <= 127 {
		return ""
	}
	return v4.String()
}
