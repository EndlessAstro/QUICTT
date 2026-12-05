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
	URIScheme          = "quictt://"
	DefaultPort        = 56000
	DefaultMTU         = 1280
	MinMTU             = 1180
	MaxMTU             = 1400
	DefaultTurnStreams = 6
	MaxTurnStreams     = 16
	// MaxVKLinks bounds a shareable profile: providers allocate one relay
	// session per link, and more than a few links only bloats QR codes.
	MaxVKLinks = 16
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

// ParseVKLinks splits a VK field into individual call links/hashes and
// validates every item. Empty input yields no links. Duplicates are removed so
// a profile can never spend two provider slots on the same call.
func ParseVKLinks(raw string) ([]string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, nil
	}
	seen := make(map[string]struct{})
	links := make([]string, 0, 2)
	for _, part := range vkSeparator.Split(s, -1) {
		item := strings.TrimSpace(part)
		if item == "" {
			continue
		}
		if err := validateVKItem(item); err != nil {
			return nil, err
		}
		if _, dup := seen[item]; dup {
			continue
		}
		seen[item] = struct{}{}
		links = append(links, item)
	}
	if len(links) > MaxVKLinks {
		return nil, fmt.Errorf("protocol: too many vk links (max %d)", MaxVKLinks)
	}
	return links, nil
}

// ValidateVKLink accepts an empty value, one or more VK call hashes, or VK
// Calls join links. Anything carrying an access token is rejected so tokens
// can never leak into profiles, QR codes or logs.
func ValidateVKLink(raw string) error {
	_, err := ParseVKLinks(raw)
	return err
}

func validateVKItem(s string) error {
	lower := strings.ToLower(s)
	if strings.Contains(lower, "access_token") || strings.Contains(lower, "token=") {
		return errors.New("protocol: vk must be a call link/hash, not an access token")
	}
	if strings.Contains(lower, "http://") || strings.Contains(lower, "https://") {
		const marker = "/call/join/"
		idx := strings.Index(lower, marker)
		if idx < 0 {
			return errors.New("protocol: vk link must contain /call/join/<hash>")
		}
		hash := s[idx+len(marker):]
		if cut := strings.IndexAny(hash, "?#"); cut >= 0 {
			hash = hash[:cut]
		}
		hash = strings.Trim(hash, "/")
		if !vkHashPattern.MatchString(hash) {
			return errors.New("protocol: vk link must contain a valid call hash")
		}
		return nil
	}
	if !vkHashPattern.MatchString(s) {
		return errors.New("protocol: invalid vk call hash")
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
