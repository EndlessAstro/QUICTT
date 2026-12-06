package config

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/EndlessAstro/QUICTT/core/protocol"
	"github.com/EndlessAstro/QUICTT/core/transport"
)

const (
	DefaultListenAddr   = "0.0.0.0:56000"
	DefaultWebUIAddr    = "0.0.0.0:2223"
	DefaultSubnetCIDR   = "10.77.0.0/24"
	DefaultServerIP     = "10.77.0.1"
	DefaultSubnetMask   = "255.255.255.0"
	DefaultInterfaceTag = "QUICTT"
)

// ClientRecord stores a provisioned client device and its traffic statistics.
type ClientRecord struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Token      string `json:"token"`
	AssignedIP string `json:"assigned_ip"`
	Disabled   bool   `json:"disabled"`
	ExpiresAt  int64  `json:"expires_at"` // Unix seconds, 0 = never
	// VK is an optional VK Calls join link/hash handed to this client's
	// quictt:// profile. Access tokens are never stored here.
	VK        string `json:"vk,omitempty"`
	TxBytes   uint64 `json:"tx_bytes"`
	RxBytes   uint64 `json:"rx_bytes"`
	CreatedAt int64  `json:"created_at"`
	LastSeen  int64  `json:"last_seen"`
}

// ServerConfig holds persisted daemon, network, Netcraze tag, and client configuration.
type ServerConfig struct {
	ListenAddr        string         `json:"listen_addr"`
	WebUIAddr         string         `json:"web_ui_addr"`
	PublicHost        string         `json:"public_host"`
	SubnetCIDR        string         `json:"subnet_cidr"`
	ServerIP          string         `json:"server_ip"`
	SubnetMask        string         `json:"subnet_mask"`
	MTU               int            `json:"mtu"`
	DNS               []string       `json:"dns"`
	InterfaceTag      string         `json:"interface_tag"`
	OpkgTunIndex      int            `json:"opkg_tun_index"` // -1 = auto
	ObfsKey           string         `json:"obfs_key"`
	CertPin           string         `json:"cert_pin"`
	WebUIPasswordHash string         `json:"web_ui_password_hash,omitempty"`
	Clients           []ClientRecord `json:"clients"`
}

// Store provides thread-safe persistent configuration and TLS cert management.
type Store struct {
	mu      sync.RWMutex
	dir     string
	cfgPath string
	cfg     ServerConfig
	cert    tls.Certificate
}

// LoadOrInit loads existing server state from dir or initializes fresh keys, certs, and config.
func LoadOrInit(dir string) (*Store, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("config: dir is required")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create config dir: %w", err)
	}

	s := &Store{
		dir:     dir,
		cfgPath: filepath.Join(dir, "config.json"),
	}

	if raw, err := os.ReadFile(s.cfgPath); err == nil {
		if err := json.Unmarshal(raw, &s.cfg); err != nil {
			return nil, fmt.Errorf("parse config.json: %w", err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read config.json: %w", err)
	}

	if err := s.applyDefaults(); err != nil {
		return nil, err
	}
	if err := s.loadOrCreateCert(); err != nil {
		return nil, err
	}
	if err := s.saveLocked(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) applyDefaults() error {
	if s.cfg.ListenAddr == "" {
		s.cfg.ListenAddr = DefaultListenAddr
	}
	if s.cfg.WebUIAddr == "" {
		s.cfg.WebUIAddr = DefaultWebUIAddr
	} else {
		s.cfg.WebUIAddr = normalizeWebUIAddr(strings.TrimSpace(s.cfg.WebUIAddr))
	}
	if s.cfg.SubnetCIDR == "" {
		s.cfg.SubnetCIDR = DefaultSubnetCIDR
	}
	if s.cfg.ServerIP == "" {
		s.cfg.ServerIP = DefaultServerIP
	}
	if s.cfg.SubnetMask == "" {
		s.cfg.SubnetMask = DefaultSubnetMask
	}
	if s.cfg.MTU == 0 {
		s.cfg.MTU = protocol.DefaultMTU
	}
	if len(s.cfg.DNS) == 0 {
		s.cfg.DNS = []string{"1.1.1.1", "8.8.8.8"}
	}
	if s.cfg.InterfaceTag == "" {
		s.cfg.InterfaceTag = DefaultInterfaceTag
	}
	if s.cfg.OpkgTunIndex < -1 {
		s.cfg.OpkgTunIndex = -1
	}
	if s.cfg.ObfsKey == "" {
		k := make([]byte, 32)
		if _, err := rand.Read(k); err != nil {
			return fmt.Errorf("generate obfs_key: %w", err)
		}
		s.cfg.ObfsKey = hex.EncodeToString(k)
	}
	return nil
}

func (s *Store) loadOrCreateCert() error {
	crtPath := filepath.Join(s.dir, "server.crt")
	keyPath := filepath.Join(s.dir, "server.key")

	if cert, err := tls.LoadX509KeyPair(crtPath, keyPath); err == nil && len(cert.Certificate) > 0 {
		sum := sha256.Sum256(cert.Certificate[0])
		s.cert = cert
		s.cfg.CertPin = hex.EncodeToString(sum[:])
		return nil
	}

	cert, pin, err := transport.GenerateSelfSignedCert()
	if err != nil {
		return err
	}
	privBytes, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	if err != nil {
		return fmt.Errorf("marshal private key: %w", err)
	}

	crtPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privBytes})

	if err := os.WriteFile(crtPath, crtPEM, 0o644); err != nil {
		return fmt.Errorf("write server.crt: %w", err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		return fmt.Errorf("write server.key: %w", err)
	}

	s.cert = cert
	s.cfg.CertPin = pin
	return nil
}

func (s *Store) saveLocked() error {
	raw, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	tmpPath := s.cfgPath + ".tmp"
	if err := os.WriteFile(tmpPath, raw, 0o600); err != nil {
		return fmt.Errorf("write config.json.tmp: %w", err)
	}
	if err := os.Rename(tmpPath, s.cfgPath); err != nil {
		return fmt.Errorf("rename config.json: %w", err)
	}
	return nil
}

// Save persists the current configuration atomically to disk.
func (s *Store) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveLocked()
}

// Config returns a copy of the current ServerConfig.
func (s *Store) Config() ServerConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	cp := s.cfg
	cp.DNS = append([]string(nil), s.cfg.DNS...)
	cp.Clients = append([]ClientRecord(nil), s.cfg.Clients...)
	return cp
}

// TLSCertificate returns the server's loaded TLS certificate.
func (s *Store) TLSCertificate() tls.Certificate {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cert
}

// ObfsKeyBytes returns the decoded 32-byte obfuscation key.
func (s *Store) ObfsKeyBytes() ([]byte, error) {
	s.mu.RLock()
	hexKey := s.cfg.ObfsKey
	s.mu.RUnlock()
	return hex.DecodeString(hexKey)
}

// UpdateNetwork updates public host, interface tag, and/or MTU cleanly.
func (s *Store) UpdateNetwork(publicHost, tag string, mtu int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(publicHost) != "" {
		s.cfg.PublicHost = strings.TrimSpace(publicHost)
	}
	if strings.TrimSpace(tag) != "" {
		s.cfg.InterfaceTag = strings.TrimSpace(tag)
	}
	if mtu != 0 {
		if mtu < protocol.MinMTU || mtu > protocol.MaxMTU {
			return fmt.Errorf("config: MTU %d out of range [%d..%d]", mtu, protocol.MinMTU, protocol.MaxMTU)
		}
		s.cfg.MTU = mtu
	}
	return s.saveLocked()
}

// SetWebUIPasswordHash stores a bcrypt password hash for Web UI auth (empty disables auth).
func (s *Store) SetWebUIPasswordHash(hash string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.WebUIPasswordHash = strings.TrimSpace(hash)
	return s.saveLocked()
}

// UpdateDNS validates and persists the DNS resolver list pushed to clients.
func (s *Store) UpdateDNS(dns []string) error {
	cleaned := make([]string, 0, len(dns))
	for _, entry := range dns {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		if net.ParseIP(trimmed) == nil {
			return fmt.Errorf("config: invalid DNS IP %q", trimmed)
		}
		cleaned = append(cleaned, trimmed)
	}
	if len(cleaned) == 0 {
		return errors.New("config: at least one DNS server IP is required")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.DNS = cleaned
	return s.saveLocked()
}

// UpdateNetworkSettings updates all editable network parameters atomically from the Web UI.
func (s *Store) UpdateNetworkSettings(publicHost, tag string, mtu int, dns []string, listenAddr, webUIAddr string) error {
	cleanedDNS := make([]string, 0, len(dns))
	for _, entry := range dns {
		trimmed := strings.TrimSpace(entry)
		if trimmed == "" {
			continue
		}
		if net.ParseIP(trimmed) == nil {
			return fmt.Errorf("config: invalid DNS IP %q", trimmed)
		}
		cleanedDNS = append(cleanedDNS, trimmed)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.cfg.PublicHost = strings.TrimSpace(publicHost)
	if strings.TrimSpace(tag) != "" {
		s.cfg.InterfaceTag = strings.TrimSpace(tag)
	}
	if mtu != 0 {
		if mtu < protocol.MinMTU || mtu > protocol.MaxMTU {
			return fmt.Errorf("config: MTU %d out of range [%d..%d]", mtu, protocol.MinMTU, protocol.MaxMTU)
		}
		s.cfg.MTU = mtu
	}
	if len(cleanedDNS) > 0 {
		s.cfg.DNS = cleanedDNS
	}
	if strings.TrimSpace(listenAddr) != "" {
		if _, _, err := net.SplitHostPort(strings.TrimSpace(listenAddr)); err != nil {
			return fmt.Errorf("config: invalid listen_addr %q: %w", listenAddr, err)
		}
		s.cfg.ListenAddr = strings.TrimSpace(listenAddr)
	}
	if strings.TrimSpace(webUIAddr) != "" {
		addr := strings.TrimSpace(webUIAddr)
		if _, _, err := net.SplitHostPort(addr); err != nil {
			return fmt.Errorf("config: invalid web_ui_addr %q: %w", webUIAddr, err)
		}
		s.cfg.WebUIAddr = normalizeWebUIAddr(addr)
	}
	return s.saveLocked()
}

// normalizeWebUIAddr makes a wildcard Web UI bind reachable from the LAN.
//
// "0.0.0.0:2223" and ":2223" listen on every interface, so they are left
// alone. A concrete address without a port (for example "192.168.1.1", which
// an older panel accepted) would otherwise mean "this port number on every
// interface" after SplitHostPort, so the default port is appended explicitly.
func normalizeWebUIAddr(addr string) string {
	addr = strings.TrimSpace(addr)
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		_, defPort, _ := net.SplitHostPort(DefaultWebUIAddr)
		if ip := net.ParseIP(addr); ip != nil {
			return net.JoinHostPort(addr, defPort)
		}
		if !strings.Contains(addr, ":") && addr != "" {
			return net.JoinHostPort(addr, defPort)
		}
		return addr
	}
	if port == "" || port == "0" {
		_, defPort, _ := net.SplitHostPort(DefaultWebUIAddr)
		return net.JoinHostPort(host, defPort)
	}
	return addr
}

// SetListenAddresses overrides ListenAddr and/or WebUIAddr when non-empty.
func (s *Store) SetListenAddresses(listenAddr, webUIAddr string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.TrimSpace(listenAddr) != "" {
		s.cfg.ListenAddr = strings.TrimSpace(listenAddr)
	}
	if strings.TrimSpace(webUIAddr) != "" {
		s.cfg.WebUIAddr = normalizeWebUIAddr(strings.TrimSpace(webUIAddr))
	}
	return s.saveLocked()
}

// AddClient creates a new client record with a unique token and IP in SubnetCIDR.
// An optional VK Calls join link/hash can be attached to the generated profile.
func (s *Store) AddClient(name string, expiresAt int64, vkLink ...string) (ClientRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if strings.TrimSpace(name) == "" {
		name = fmt.Sprintf("Device-%d", len(s.cfg.Clients)+1)
	}
	vk := ""
	if len(vkLink) > 0 {
		vk = strings.TrimSpace(vkLink[0])
	}
	if err := protocol.ValidateVKLink(vk); err != nil {
		return ClientRecord{}, err
	}
	ip, err := s.allocateIPLocked()
	if err != nil {
		return ClientRecord{}, err
	}
	var idRaw [8]byte
	var tokRaw [16]byte
	if _, err := rand.Read(idRaw[:]); err != nil {
		return ClientRecord{}, err
	}
	if _, err := rand.Read(tokRaw[:]); err != nil {
		return ClientRecord{}, err
	}

	rec := ClientRecord{
		ID:         hex.EncodeToString(idRaw[:]),
		Name:       strings.TrimSpace(name),
		Token:      hex.EncodeToString(tokRaw[:]),
		AssignedIP: ip,
		ExpiresAt:  expiresAt,
		VK:         vk,
		CreatedAt:  time.Now().Unix(),
	}
	s.cfg.Clients = append(s.cfg.Clients, rec)
	if err := s.saveLocked(); err != nil {
		return ClientRecord{}, err
	}
	return rec, nil
}

func (s *Store) allocateIPLocked() (string, error) {
	_, ipNet, err := net.ParseCIDR(s.cfg.SubnetCIDR)
	if err != nil {
		return "", fmt.Errorf("parse subnet %q: %w", s.cfg.SubnetCIDR, err)
	}
	base4 := ipNet.IP.To4()
	if base4 == nil {
		return "", errors.New("config: only IPv4 client subnets are supported currently")
	}
	used := map[string]bool{
		s.cfg.ServerIP: true,
	}
	for _, c := range s.cfg.Clients {
		used[c.AssignedIP] = true
	}

	ones, bits := ipNet.Mask.Size()
	total := uint32(1) << (bits - ones)
	baseUint := binary.BigEndian.Uint32(base4)

	for offset := uint32(2); offset < total-1; offset++ {
		var cand [4]byte
		binary.BigEndian.PutUint32(cand[:], baseUint+offset)
		ipStr := net.IP(cand[:]).String()
		if !used[ipStr] {
			return ipStr, nil
		}
	}
	return "", errors.New("config: no free client IPs left in subnet")
}

// RemoveClient deletes a client by ID.
func (s *Store) RemoveClient(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, c := range s.cfg.Clients {
		if c.ID == id {
			s.cfg.Clients = append(s.cfg.Clients[:i], s.cfg.Clients[i+1:]...)
			return s.saveLocked()
		}
	}
	return fmt.Errorf("config: client %q not found", id)
}

// SetClientDisabled enables or disables a client by ID.
func (s *Store) SetClientDisabled(id string, disabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.Clients {
		if s.cfg.Clients[i].ID == id {
			s.cfg.Clients[i].Disabled = disabled
			return s.saveLocked()
		}
	}
	return fmt.Errorf("config: client %q not found", id)
}

// ListClients returns a copy of all provisioned clients.
func (s *Store) ListClients() []ClientRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]ClientRecord(nil), s.cfg.Clients...)
}

// Authenticate verifies a client token at time now.
// Returns (ClientRecord, "") on success, or (zero, deniedCode) on rejection.
func (s *Store) Authenticate(token string, now time.Time) (ClientRecord, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.Clients {
		c := &s.cfg.Clients[i]
		if c.Token == token {
			if c.Disabled {
				return ClientRecord{}, "disabled"
			}
			if c.ExpiresAt > 0 && now.Unix() > c.ExpiresAt {
				return ClientRecord{}, "expired"
			}
			c.LastSeen = now.Unix()
			return *c, ""
		}
	}
	return ClientRecord{}, "wrong_token"
}

// AddTraffic increments tx/rx byte counters for a client in memory.
func (s *Store) AddTraffic(clientID string, tx, rx uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.Clients {
		if s.cfg.Clients[i].ID == clientID {
			s.cfg.Clients[i].TxBytes += tx
			s.cfg.Clients[i].RxBytes += rx
			s.cfg.Clients[i].LastSeen = time.Now().Unix()
			return
		}
	}
}

// ClientURI generates a quictt:// URI for clientID using hostOverride or PublicHost.
// An optional vkLink override is embedded as the profile's VK call join link.
func (s *Store) ClientURI(clientID, hostOverride, modeOverride string, vkLink ...string) (string, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var found *ClientRecord
	for i := range s.cfg.Clients {
		if s.cfg.Clients[i].ID == clientID {
			found = &s.cfg.Clients[i]
			break
		}
	}
	if found == nil {
		return "", fmt.Errorf("config: client %q not found", clientID)
	}

	host := strings.TrimSpace(hostOverride)
	if host == "" {
		host = strings.TrimSpace(s.cfg.PublicHost)
	}
	if host == "" {
		host = "203.0.113.10"
	}

	port := protocol.DefaultPort
	if _, portStr, err := net.SplitHostPort(s.cfg.ListenAddr); err == nil {
		if p, convErr := strconv.Atoi(portStr); convErr == nil && p > 0 {
			port = p
		}
	}

	mode := strings.TrimSpace(modeOverride)
	if mode == "" {
		// A VK Teams profile is useless on "direct": the whole point of the
		// marker is to reach the server through TURN relays, so such profiles
		// default to the TURN pool instead of a direct QUIC dial.
		mode = "direct"
		if vk := found.VK; strings.EqualFold(strings.TrimSpace(vk), protocol.VKTeamsMarkerValue) {
			mode = "turn"
		}
	}

	vk := found.VK
	if len(vkLink) > 0 && strings.TrimSpace(vkLink[0]) != "" {
		vk = strings.TrimSpace(vkLink[0])
	}

	prof := protocol.Profile{
		V:           protocol.ProtocolVersion,
		Name:        found.Name,
		Host:        host,
		Port:        port,
		Token:       found.Token,
		ObfsKey:     s.cfg.ObfsKey,
		CertPin:     s.cfg.CertPin,
		Mode:        mode,
		MTU:         s.cfg.MTU,
		DNS:         append([]string(nil), s.cfg.DNS...),
		TurnStreams: protocol.DefaultTurnStreams,
		VK:          vk,
	}
	return protocol.EncodeURI(prof)
}
