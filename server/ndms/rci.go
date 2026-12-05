package ndms

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultRCIBaseURL = "http://127.0.0.1:79/rci"
	maxOpkgTunSlots   = 32
)

// ErrNotNDMS indicates that no local Netcraze/Keenetic RCI daemon is reachable
// (for example, when running on a standard Linux VPS).
var ErrNotNDMS = errors.New("ndms: local RCI endpoint unavailable")

// OpkgTunSpec describes the allocated NDMS OpkgTun interface and its Linux kernel name.
type OpkgTunSpec struct {
	Index      int    `json:"index"`
	NDMSName   string `json:"ndms_name"`   // e.g. OpkgTun2
	KernelName string `json:"kernel_name"` // e.g. opkgtun2
	Tag        string `json:"tag"`         // e.g. QUICTT
	Address    string `json:"address"`     // e.g. 10.77.0.1
	Mask       string `json:"mask"`        // e.g. 255.255.255.0
	MTU        int    `json:"mtu"`         // e.g. 1280
}

// Client communicates with the local Netcraze/Keenetic NDMS RCI HTTP API.
type Client struct {
	BaseURL    string
	HTTPClient *http.Client
}

// NewClient creates an RCI client targeting DefaultRCIBaseURL if baseURL is empty.
func NewClient(baseURL string) *Client {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultRCIBaseURL
	}
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		HTTPClient: &http.Client{
			Timeout: 5 * time.Second,
		},
	}
}

type rciIfaceInfo struct {
	Description string `json:"description"`
}

// DetectAndAllocate queries NDMS interfaces and selects a slot for QUICTT without
// colliding with existing awg-manager or other OpkgTun interfaces.
func (c *Client) DetectAndAllocate(ctx context.Context, tag string, preferredIndex int) (OpkgTunSpec, error) {
	if strings.TrimSpace(tag) == "" {
		tag = "QUICTT"
	}
	ifaces, err := c.fetchInterfaces(ctx)
	if err != nil {
		return OpkgTunSpec{}, err
	}

	if preferredIndex >= 0 && preferredIndex < maxOpkgTunSlots {
		return OpkgTunSpec{
			Index:      preferredIndex,
			NDMSName:   fmt.Sprintf("OpkgTun%d", preferredIndex),
			KernelName: fmt.Sprintf("opkgtun%d", preferredIndex),
			Tag:        tag,
		}, nil
	}

	used := make(map[int]bool)
	for name, info := range ifaces {
		idx, ok := parseOpkgTunIndex(name)
		if !ok {
			continue
		}
		used[idx] = true
		if strings.TrimSpace(info.Description) == strings.TrimSpace(tag) {
			return OpkgTunSpec{
				Index:      idx,
				NDMSName:   fmt.Sprintf("OpkgTun%d", idx),
				KernelName: fmt.Sprintf("opkgtun%d", idx),
				Tag:        tag,
			}, nil
		}
	}

	for idx := 0; idx < maxOpkgTunSlots; idx++ {
		if !used[idx] {
			return OpkgTunSpec{
				Index:      idx,
				NDMSName:   fmt.Sprintf("OpkgTun%d", idx),
				KernelName: fmt.Sprintf("opkgtun%d", idx),
				Tag:        tag,
			}, nil
		}
	}
	return OpkgTunSpec{}, errors.New("ndms: no free OpkgTun slots available")
}

func parseOpkgTunIndex(name string) (int, bool) {
	lower := strings.ToLower(strings.TrimSpace(name))
	if !strings.HasPrefix(lower, "opkgtun") {
		return 0, false
	}
	idx, err := strconv.Atoi(strings.TrimPrefix(lower, "opkgtun"))
	if err != nil || idx < 0 {
		return 0, false
	}
	return idx, true
}

func (c *Client) fetchInterfaces(ctx context.Context) (map[string]rciIfaceInfo, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/show/interface", nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotNDMS, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("ndms: show/interface returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("ndms: read show/interface: %w", err)
	}
	var out map[string]rciIfaceInfo
	if err := json.Unmarshal(body, &out); err != nil {
		return nil, fmt.Errorf("ndms: parse show/interface: %w", err)
	}
	return out, nil
}

// Activate creates the OpkgTunX interface if absent, sets description tag, private security-level,
// IPv4 address/mask, MTU, TCP MSS clamping, brings it UP, and saves NDMS configuration.
// Must be invoked BEFORE opening /dev/net/tun so NDMS creates the interface record cleanly (F569).
func (c *Client) Activate(ctx context.Context, spec OpkgTunSpec) error {
	if spec.NDMSName == "" {
		spec.NDMSName = fmt.Sprintf("OpkgTun%d", spec.Index)
	}
	if spec.Tag == "" {
		spec.Tag = "QUICTT"
	}

	// Step 1: ensure OpkgTunX exists in NDMS running-config.
	exists := false
	if ifaces, err := c.fetchInterfaces(ctx); err == nil {
		if _, ok := ifaces[spec.NDMSName]; ok {
			exists = true
		}
	}
	if !exists {
		if err := c.postRCI(ctx, map[string]any{
			"interface": map[string]any{
				spec.NDMSName: map[string]any{},
			},
		}); err != nil {
			// Ignore "already exists" if a non-empty interface wasn't returned by show/interface.
			if !strings.Contains(strings.ToLower(err.Error()), "already") {
				return fmt.Errorf("create %s: %w", spec.NDMSName, err)
			}
		}
	}

	// Step 2: configure description tag, private security-level, IPv4 address, MTU, TCP MSS clamping, and UP.
	ipCfg := map[string]any{
		"address": map[string]any{
			"address": spec.Address,
			"mask":    spec.Mask,
		},
		"tcp": map[string]any{
			"adjust-mss": map[string]any{
				"pmtu": true,
			},
		},
	}
	if spec.MTU > 0 {
		ipCfg["mtu"] = spec.MTU
	}
	if err := c.postRCI(ctx, map[string]any{
		"interface": map[string]any{
			spec.NDMSName: map[string]any{
				"description":    spec.Tag,
				"security-level": map[string]any{"private": true},
				"ip":             ipCfg,
				"up":             true,
			},
		},
	}); err != nil {
		return fmt.Errorf("configure %s: %w", spec.NDMSName, err)
	}

	// Step 3: persist configuration in NDMS flash.
	if err := c.postRCI(ctx, map[string]any{
		"system": map[string]any{
			"configuration": map[string]any{
				"save": map[string]any{},
			},
		},
	}); err != nil {
		return fmt.Errorf("save NDMS configuration: %w", err)
	}
	return nil
}

// UpdateTag updates the interface description tag visible in NDMS and firc.
func (c *Client) UpdateTag(ctx context.Context, ndmsName, newTag string) error {
	if err := c.postRCI(ctx, map[string]any{
		"interface": map[string]any{
			ndmsName: map[string]any{
				"description": strings.TrimSpace(newTag),
			},
		},
	}); err != nil {
		return err
	}
	return c.postRCI(ctx, map[string]any{
		"system": map[string]any{
			"configuration": map[string]any{
				"save": map[string]any{},
			},
		},
	})
}

func (c *Client) postRCI(ctx context.Context, payload any) error {
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrNotNDMS, err)
	}
	defer resp.Body.Close()

	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if resp.StatusCode >= 400 {
		return fmt.Errorf("ndms: RCI POST returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if readErr != nil {
		return fmt.Errorf("ndms: read RCI response: %w", readErr)
	}
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) > 0 {
		var parsed any
		if err := json.Unmarshal(trimmed, &parsed); err == nil {
			if rciErr := findRCIError(parsed); rciErr != "" {
				return fmt.Errorf("ndms: RCI error: %s", rciErr)
			}
		}
	}
	return nil
}

// findRCIError recursively inspects a parsed NDMS RCI JSON response for status="error"
// entries (NDMS frequently returns HTTP 200 OK even when a command fails).
func findRCIError(v any) string {
	switch val := v.(type) {
	case map[string]any:
		if st, ok := val["status"].(string); ok && strings.EqualFold(st, "error") {
			if msg, ok := val["message"].(string); ok && strings.TrimSpace(msg) != "" {
				if ident, ok := val["ident"].(string); ok && ident != "" {
					return fmt.Sprintf("%s (%s)", msg, ident)
				}
				return msg
			}
			return "command failed"
		}
		for _, child := range val {
			if errMsg := findRCIError(child); errMsg != "" {
				return errMsg
			}
		}
	case []any:
		for _, item := range val {
			if errMsg := findRCIError(item); errMsg != "" {
				return errMsg
			}
		}
	}
	return ""
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return http.DefaultClient
}
