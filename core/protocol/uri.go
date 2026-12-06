package protocol

import (
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

const (
	URIScheme = "quictt://"
	// DefaultPort is the UDP port of the QUICTT server.
	DefaultPort = 56000
	// DefaultMTU is 1360: the TURN/SRTP and QUIC framing overhead (roughly
	// 90-140 bytes) then still fits inside a 1500-byte path MTU, while the
	// payload per packet is about 6% larger than the old 1280 value. That
	// matters because TURN relays cap packets-per-second before bytes-per-second.
	DefaultMTU = 1360
	MinMTU     = 1180
	MaxMTU     = 1400
	// DefaultTurnStreams matches the qWDTT pool size: VK grants TURN allocations
	// per call, and 9 relays are needed to saturate a 50+ Mbit/s uplink.
	DefaultTurnStreams = 9
	MaxTurnStreams     = 16
	// MaxVKLinks is kept for profile compatibility, but only the single
	// "vkteams" marker is accepted: VK disabled anonymous call joins.
	MaxVKLinks = 1
)

// Profile represents a client connection configuration encoded in a quictt:// URI.
type Profile struct {
	V           int      `json:"v"`
	Name        string   `json:"name"`
	Host        string   `json:"host"`
	Port        int      `json:"port"`
	Token       string   `json:"token"`
	ObfsKey     string   `json:"obfs_key"`
	CertPin     string   `json:"cert_pin"`
	Mode        string   `json:"mode"`
	MTU         int      `json:"mtu"`
	DNS         []string `json:"dns,omitempty"`
	TurnStreams int      `json:"turn_streams,omitempty"`
	// VK is an optional list of VK Calls join links or hashes pre-provisioned
	// by the server. Items are separated by newlines, commas or semicolons.
	// Only anonymous hash mode is allowed here; access tokens must never be
	// embedded in a shareable quictt:// URI or QR code.
	VK string `json:"vk,omitempty"`
}

// ApplyDefaults fills omitted optional fields with protocol defaults.
func (p *Profile) ApplyDefaults() {
	if p.V == 0 {
		p.V = ProtocolVersion
	}
	if p.Port == 0 {
		p.Port = DefaultPort
	}
	if p.Mode == "" {
		p.Mode = "direct"
	}
	if p.MTU == 0 {
		p.MTU = DefaultMTU
	}
	if p.TurnStreams == 0 {
		p.TurnStreams = DefaultTurnStreams
	}
}

// Validate checks that all required fields and bounds conform to QUICTT v1.
func (p Profile) Validate() error {
	if p.V != ProtocolVersion {
		return fmt.Errorf("protocol: unsupported profile version %d", p.V)
	}
	if strings.TrimSpace(p.Host) == "" {
		return errors.New("protocol: host is required")
	}
	if p.Port < 1 || p.Port > 65535 {
		return fmt.Errorf("protocol: invalid port %d", p.Port)
	}
	if strings.TrimSpace(p.Token) == "" {
		return errors.New("protocol: token is required")
	}
	if err := validateHex32("obfs_key", p.ObfsKey); err != nil {
		return err
	}
	if err := validateHex32("cert_pin", p.CertPin); err != nil {
		return err
	}
	switch p.Mode {
	case "direct", "turn", "auto":
	default:
		return fmt.Errorf("protocol: invalid mode %q", p.Mode)
	}
	if p.MTU < MinMTU || p.MTU > MaxMTU {
		return fmt.Errorf("protocol: MTU %d out of range [%d..%d]", p.MTU, MinMTU, MaxMTU)
	}
	if p.TurnStreams < 1 || p.TurnStreams > MaxTurnStreams {
		return fmt.Errorf("protocol: turn_streams %d out of range [1..%d]", p.TurnStreams, MaxTurnStreams)
	}
	if err := ValidateVKLink(p.VK); err != nil {
		return err
	}
	return nil
}

var (
	vkHashPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{3,128}$`)
	vkSeparator   = regexp.MustCompile(`[\r\n,;]+`)
)

// VKTeamsMarkerValue is the only VK value a shareable profile may carry: it
// selects the anonymous VK Teams flow, where the client mints its own call.
const VKTeamsMarkerValue = "vkteams"

// ParseVKLinks splits a VK field into individual items. Since VK disabled
// anonymous call joins, the only accepted value is the VK Teams marker; call
// links and hashes are rejected with an explicit error. Empty input yields no
// links.
func ParseVKLinks(raw string) ([]string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, nil
	}
	links := make([]string, 0, 1)
	for _, part := range vkSeparator.Split(s, -1) {
		item := strings.TrimSpace(part)
		if item == "" {
			continue
		}
		if err := validateVKItem(item); err != nil {
			return nil, err
		}
		if len(links) == 0 {
			links = append(links, item)
		}
	}
	return links, nil
}

// ValidateVKLink accepts an empty value or the VK Teams marker. VK call
// links/hashes and access tokens are rejected: the first because VK disabled
// anonymous joins, the second so tokens can never leak into profiles, QR codes
// or logs.
func ValidateVKLink(raw string) error {
	_, err := ParseVKLinks(raw)
	return err
}

func validateVKItem(s string) error {
	lower := strings.ToLower(s)
	if strings.Contains(lower, "access_token") || strings.Contains(lower, "token=") {
		return errors.New("protocol: vk must not carry an access token")
	}
	if lower != VKTeamsMarkerValue {
		return errors.New("protocol: vk must be the \"vkteams\" marker — VK disabled anonymous call links, use VK Teams instead")
	}
	return nil
}

// ObfsKeyBytes decodes the 64-hex ObfsKey into 32 raw bytes.
func (p Profile) ObfsKeyBytes() ([]byte, error) {
	if err := validateHex32("obfs_key", p.ObfsKey); err != nil {
		return nil, err
	}
	return hex.DecodeString(p.ObfsKey)
}

func validateHex32(name, val string) error {
	b, err := hex.DecodeString(strings.TrimSpace(val))
	if err != nil || len(b) != 32 {
		return fmt.Errorf("protocol: %s must be 64 hex characters", name)
	}
	return nil
}

// EncodeURI serializes and validates p into a quictt:// URI without base64 padding.
func EncodeURI(p Profile) (string, error) {
	p.ApplyDefaults()
	if err := p.Validate(); err != nil {
		return "", err
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return "", fmt.Errorf("marshal profile: %w", err)
	}
	return URIScheme + base64.RawURLEncoding.EncodeToString(raw), nil
}

// DecodeURI parses and validates a quictt:// URI string.
func DecodeURI(rawURI string) (Profile, error) {
	trimmed := strings.TrimSpace(rawURI)
	if !strings.HasPrefix(trimmed, URIScheme) {
		return Profile{}, errors.New("protocol: URI must start with quictt://")
	}
	encoded := strings.TrimPrefix(trimmed, URIScheme)
	rawJSON, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		// Also tolerate padded base64url if produced by external tools.
		rawJSON, err = base64.URLEncoding.DecodeString(encoded)
		if err != nil {
			return Profile{}, fmt.Errorf("protocol: decode base64url: %w", err)
		}
	}
	var p Profile
	if err := json.Unmarshal(rawJSON, &p); err != nil {
		return Profile{}, fmt.Errorf("protocol: parse profile JSON: %w", err)
	}
	p.ApplyDefaults()
	if err := p.Validate(); err != nil {
		return Profile{}, err
	}
	return p, nil
}
