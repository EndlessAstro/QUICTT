package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/EndlessAstro/QUICTT/core/protocol"
	"github.com/EndlessAstro/QUICTT/core/turnvk"
	"github.com/EndlessAstro/QUICTT/server/config"
	"github.com/EndlessAstro/QUICTT/server/daemon"
	"github.com/EndlessAstro/QUICTT/server/ndms"
)

const defaultReleaseCheckURL = "https://api.github.com/repos/EndlessAstro/QUICTT/releases/latest"

// DaemonView exposes live tunnel telemetry needed by the Web UI API.
type DaemonView interface {
	ActiveClients() []daemon.ActiveClientSnapshot
	DroppedPackets() uint64
	ReceivedPackets() uint64
	FirewallRuleState() (present, checked bool, detail string)
	WebFirewallRuleState() (present, checked bool, detail string)
}

// TagUpdater applies live NDMS OpkgTun interface tag changes.
type TagUpdater interface {
	UpdateTag(ctx context.Context, ndmsName, newTag string) error
}

// RuntimeInfo describes runtime environment details of the running daemon.
type RuntimeInfo struct {
	Version          string
	StartTime        time.Time
	TUNName          string
	NDMSName         string
	NDMSManaged      bool
	ReleaseCheckURL  string
	DetectPublicHost func(ctx context.Context) (ndms.DetectedHost, error)
}

// Server serves the embedded Web UI and REST/WebSocket control plane API.
type Server struct {
	store      *config.Store
	daemon     DaemonView
	logs       *LogBuffer
	tagUpdater TagUpdater
	runtime    RuntimeInfo
	sessions   *sessionStore
	httpClient *http.Client
	handler    http.Handler
	httpSrv    *http.Server
	ln         net.Listener
}

// NewServer constructs the Web UI API Server without starting network listeners yet.
func NewServer(store *config.Store, d DaemonView, logs *LogBuffer, tagUpdater TagUpdater, rt RuntimeInfo) (*Server, error) {
	if store == nil || d == nil {
		return nil, errors.New("api: store and daemon are required")
	}
	if logs == nil {
		logs = NewLogBuffer(250)
	}
	if rt.StartTime.IsZero() {
		rt.StartTime = time.Now()
	}
	if rt.Version == "" {
		rt.Version = "dev"
	}
	if rt.ReleaseCheckURL == "" {
		rt.ReleaseCheckURL = defaultReleaseCheckURL
	}

	s := &Server{
		store:      store,
		daemon:     d,
		logs:       logs,
		tagUpdater: tagUpdater,
		runtime:    rt,
		sessions:   newSessionStore(),
		httpClient: &http.Client{Timeout: 5 * time.Second},
	}
	s.handler = s.buildHandler()
	return s, nil
}

// Handler returns the HTTP handler for testing with httptest or custom servers.
func (s *Server) Handler() http.Handler {
	return s.handler
}

// Start binds the configured WebUIAddr (default 0.0.0.0:2223) and serves HTTP/WS.
func (s *Server) Start() error {
	addr := s.store.Config().WebUIAddr
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	s.ln = ln
	s.httpSrv = &http.Server{
		Handler:           s.handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		if err := s.httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("[API] server error: %v", err)
		}
	}()
	log.Printf("[API] Web UI listening on http://%s", ln.Addr().String())
	return nil
}

// Addr returns the bound TCP listener address when running via Start().
func (s *Server) Addr() net.Addr {
	if s.ln == nil {
		return nil
	}
	return s.ln.Addr()
}

// Shutdown gracefully stops the HTTP/WebSocket server.
func (s *Server) Shutdown(ctx context.Context) error {
	if s.httpSrv == nil {
		return nil
	}
	return s.httpSrv.Shutdown(ctx)
}

func (s *Server) buildHandler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/auth/status", s.handleAuthStatus)
	mux.HandleFunc("POST /api/auth/login", s.handleAuthLogin)
	mux.HandleFunc("POST /api/auth/logout", s.handleAuthLogout)
	mux.Handle("POST /api/auth/password", s.requireAuth(http.HandlerFunc(s.handleSetPassword)))

	mux.Handle("GET /api/status", s.requireAuth(http.HandlerFunc(s.handleStatus)))
	mux.Handle("GET /api/clients", s.requireAuth(http.HandlerFunc(s.handleListClients)))
	mux.Handle("POST /api/clients", s.requireAuth(http.HandlerFunc(s.handleCreateClient)))
	mux.Handle("PATCH /api/clients/{id}", s.requireAuth(http.HandlerFunc(s.handlePatchClient)))
	mux.Handle("DELETE /api/clients/{id}", s.requireAuth(http.HandlerFunc(s.handleDeleteClient)))
	mux.Handle("GET /api/clients/{id}/uri", s.requireAuth(http.HandlerFunc(s.handleClientURI)))
	mux.Handle("POST /api/vk/teams/call", s.requireAuth(http.HandlerFunc(s.handleVKTeamsCall)))

	mux.Handle("GET /api/network", s.requireAuth(http.HandlerFunc(s.handleGetNetwork)))
	mux.Handle("PUT /api/network", s.requireAuth(http.HandlerFunc(s.handlePutNetwork)))
	mux.Handle("POST /api/network/detect", s.requireAuth(http.HandlerFunc(s.handleDetectNetwork)))

	mux.Handle("GET /api/logs", s.requireAuth(http.HandlerFunc(s.handleGetLogs)))
	mux.Handle("GET /api/updates", s.requireAuth(http.HandlerFunc(s.handleCheckUpdates)))
	mux.Handle("POST /api/updates/apply", s.requireAuth(http.HandlerFunc(s.handleApplyUpdate)))
	mux.Handle("GET /api/ws", s.requireAuth(http.HandlerFunc(s.handleWS)))

	mux.Handle("/", newStaticHandler())
	return mux
}

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hash := s.store.Config().WebUIPasswordHash
		if hash == "" {
			next.ServeHTTP(w, r)
			return
		}
		if s.sessions.valid(extractToken(r)) {
			next.ServeHTTP(w, r)
			return
		}
		writeError(w, http.StatusUnauthorized, "authentication required")
	})
}

func (s *Server) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	hash := s.store.Config().WebUIPasswordHash
	required := hash != ""
	authenticated := !required || s.sessions.valid(extractToken(r))
	writeJSON(w, http.StatusOK, map[string]any{
		"password_required": required,
		"authenticated":     authenticated,
	})
}

func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	hash := s.store.Config().WebUIPasswordHash
	if hash != "" && !verifyPassword(hash, body.Password) {
		writeError(w, http.StatusUnauthorized, "invalid password")
		return
	}
	token, err := s.sessions.create()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create session")
		return
	}
	setSessionCookie(w, token, int(sessionTTL.Seconds()))
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"token":         token,
	})
}

func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	s.sessions.revoke(extractToken(r))
	setSessionCookie(w, "", -1)
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": false})
}

func (s *Server) handleSetPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	curHash := s.store.Config().WebUIPasswordHash
	if curHash != "" && !verifyPassword(curHash, body.CurrentPassword) {
		writeError(w, http.StatusForbidden, "current password does not match")
		return
	}

	next := strings.TrimSpace(body.NewPassword)
	if next == "" {
		if err := s.store.SetWebUIPasswordHash(""); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		s.sessions.clearAll()
		setSessionCookie(w, "", -1)
		writeJSON(w, http.StatusOK, map[string]any{"password_required": false})
		return
	}
	if len(next) < 6 {
		writeError(w, http.StatusBadRequest, "password must be at least 6 characters")
		return
	}
	newHash, err := hashPassword(next)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to hash password")
		return
	}
	if err := s.store.SetWebUIPasswordHash(newHash); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.sessions.clearAll()
	token, err := s.sessions.create()
	if err == nil {
		setSessionCookie(w, token, int(sessionTTL.Seconds()))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"password_required": true,
		"token":             token,
	})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.Config()
	totalTx, totalRx := s.totalClientTraffic()
	active := s.daemon.ActiveClients()
	activeStreams := 0
	for _, a := range active {
		activeStreams += a.ActiveStreams
	}

	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	uptime := int64(time.Since(s.runtime.StartTime).Seconds())
	if uptime < 0 {
		uptime = 0
	}

	rulesPresent, rulesChecked, rulesDetail := s.daemon.FirewallRuleState()
	webRulesPresent, webRulesChecked, webRulesDetail := s.daemon.WebFirewallRuleState()

	writeJSON(w, http.StatusOK, map[string]any{
		"version":                   s.runtime.Version,
		"uptime_sec":                uptime,
		"firewall_rule_present":     rulesPresent,
		"firewall_rule_checked":     rulesChecked,
		"firewall_rule_detail":      rulesDetail,
		"web_firewall_rule_present": webRulesPresent,
		"web_firewall_rule_checked": webRulesChecked,
		"web_firewall_rule_detail":  webRulesDetail,
		"go_arch":                   runtime.GOOS + "/" + runtime.GOARCH,
		"tun_name":                  s.runtime.TUNName,
		"ndms_name":                 s.runtime.NDMSName,
		"ndms_managed":              s.runtime.NDMSManaged,
		"interface_tag":             cfg.InterfaceTag,
		"listen_addr":               cfg.ListenAddr,
		"web_ui_addr":               cfg.WebUIAddr,
		"public_host":               cfg.PublicHost,
		"mtu":                       cfg.MTU,
		"subnet_cidr":               cfg.SubnetCIDR,
		"cert_pin":                  cfg.CertPin,
		"total_clients":             len(cfg.Clients),
		"active_clients":            active,
		"active_streams":            activeStreams,
		"total_tx_bytes":            totalTx,
		"total_rx_bytes":            totalRx,
		"dropped_packets":           s.daemon.DroppedPackets(),
		"received_packets":          s.daemon.ReceivedPackets(),
		"mem_alloc_bytes":           ms.Alloc,
		"num_goroutine":             runtime.NumGoroutine(),
	})
}

type clientDTO struct {
	config.ClientRecord
	Online        bool   `json:"online"`
	ActiveStreams int    `json:"active_streams"`
	Mode          string `json:"mode,omitempty"`
	URI           string `json:"uri,omitempty"`
}

func (s *Server) handleListClients(w http.ResponseWriter, r *http.Request) {
	records := s.store.ListClients()
	active := s.daemon.ActiveClients()
	activeByID := make(map[string]daemon.ActiveClientSnapshot, len(active))
	for _, a := range active {
		activeByID[a.ClientID] = a
	}

	out := make([]clientDTO, 0, len(records))
	for _, rec := range records {
		dto := clientDTO{ClientRecord: rec}
		if a, ok := activeByID[rec.ID]; ok {
			dto.Online = true
			dto.ActiveStreams = a.ActiveStreams
			dto.Mode = a.Mode
		}
		if uri, err := s.store.ClientURI(rec.ID, "", ""); err == nil {
			dto.URI = uri
		}
		out = append(out, dto)
	}
	writeJSON(w, http.StatusOK, map[string]any{"clients": out})
}

func (s *Server) handleCreateClient(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name      string `json:"name"`
		ExpiresAt int64  `json:"expires_at"`
		Mode      string `json:"mode"`
		Host      string `json:"host"`
		VK        string `json:"vk"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	rec, err := s.store.AddClient(body.Name, body.ExpiresAt, body.VK)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	uri, err := s.store.ClientURI(rec.ID, body.Host, body.Mode, body.VK)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	log.Printf("[API] created client %q (%s, ip=%s)", rec.Name, rec.ID, rec.AssignedIP)
	writeJSON(w, http.StatusCreated, clientDTO{
		ClientRecord: rec,
		URI:          uri,
	})
}

func (s *Server) handlePatchClient(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Disabled *bool `json:"disabled"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Disabled == nil {
		writeError(w, http.StatusBadRequest, "disabled field is required")
		return
	}
	if err := s.store.SetClientDisabled(id, *body.Disabled); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	log.Printf("[API] updated client %s disabled=%v", id, *body.Disabled)
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "disabled": *body.Disabled})
}

func (s *Server) handleDeleteClient(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.RemoveClient(id); err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	log.Printf("[API] deleted client %s", id)
	writeJSON(w, http.StatusOK, map[string]any{"deleted": id})
}

func (s *Server) handleClientURI(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	host := r.URL.Query().Get("host")
	mode := r.URL.Query().Get("mode")
	vk := r.URL.Query().Get("vk")
	if vk != "" {
		if err := protocol.ValidateVKLink(vk); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	}
	uri, err := s.store.ClientURI(id, host, mode, vk)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":  id,
		"uri": uri,
	})
}

// handleVKTeamsCall provisions the anonymous VK Teams flow for a QR code.
//
// VK disabled anonymous call joins ("error 960"), so a profile can no longer
// carry someone else's call link. The marker "vkteams" makes the client mint its
// own call and credentials at connect time. TURN credentials are never returned,
// stored or prefetched here: minting on the server would only burn the guest
// registration budget.
func (s *Server) handleVKTeamsCall(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"vk":       turnvk.VKTeamsMarker,
		"mode":     "teams",
		"provider": "vk_teams",
	})
}

func (s *Server) handleGetNetwork(w http.ResponseWriter, r *http.Request) {
	cfg := s.store.Config()
	writeJSON(w, http.StatusOK, map[string]any{
		"listen_addr":    cfg.ListenAddr,
		"web_ui_addr":    cfg.WebUIAddr,
		"public_host":    cfg.PublicHost,
		"subnet_cidr":    cfg.SubnetCIDR,
		"server_ip":      cfg.ServerIP,
		"subnet_mask":    cfg.SubnetMask,
		"mtu":            cfg.MTU,
		"dns":            cfg.DNS,
		"interface_tag":  cfg.InterfaceTag,
		"opkg_tun_index": cfg.OpkgTunIndex,
		"cert_pin":       cfg.CertPin,
		"ndms_managed":   s.runtime.NDMSManaged,
		"ndms_name":      s.runtime.NDMSName,
		"tun_name":       s.runtime.TUNName,
	})
}

func (s *Server) handlePutNetwork(w http.ResponseWriter, r *http.Request) {
	var body struct {
		PublicHost   string   `json:"public_host"`
		InterfaceTag string   `json:"interface_tag"`
		MTU          int      `json:"mtu"`
		DNS          []string `json:"dns"`
		ListenAddr   string   `json:"listen_addr"`
		WebUIAddr    string   `json:"web_ui_addr"`
	}
	if err := decodeJSON(r, &body); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	prevCfg := s.store.Config()
	if err := s.store.UpdateNetworkSettings(
		body.PublicHost,
		body.InterfaceTag,
		body.MTU,
		body.DNS,
		body.ListenAddr,
		body.WebUIAddr,
	); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	newCfg := s.store.Config()
	tagWarning := ""
	if s.runtime.NDMSManaged && s.tagUpdater != nil && s.runtime.NDMSName != "" &&
		newCfg.InterfaceTag != prevCfg.InterfaceTag {
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		err := s.tagUpdater.UpdateTag(ctx, s.runtime.NDMSName, newCfg.InterfaceTag)
		cancel()
		if err != nil {
			tagWarning = err.Error()
			log.Printf("[API] warning updating NDMS tag %s -> %q: %v", s.runtime.NDMSName, newCfg.InterfaceTag, err)
		} else {
			log.Printf("[API] updated NDMS tag on %s -> %q", s.runtime.NDMSName, newCfg.InterfaceTag)
		}
	}

	resp := map[string]any{
		"listen_addr":   newCfg.ListenAddr,
		"web_ui_addr":   newCfg.WebUIAddr,
		"public_host":   newCfg.PublicHost,
		"mtu":           newCfg.MTU,
		"dns":           newCfg.DNS,
		"interface_tag": newCfg.InterfaceTag,
		"restart_needed": newCfg.ListenAddr != prevCfg.ListenAddr ||
			newCfg.WebUIAddr != prevCfg.WebUIAddr ||
			newCfg.MTU != prevCfg.MTU,
	}
	if tagWarning != "" {
		resp["ndms_warning"] = tagWarning
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDetectNetwork(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Apply *bool `json:"apply"`
	}
	if r.Body != nil {
		defer r.Body.Close()
		_ = json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body)
	}

	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()

	var detected ndms.DetectedHost
	var err error
	if s.runtime.DetectPublicHost != nil {
		detected, err = s.runtime.DetectPublicHost(ctx)
	} else {
		detected, err = ndms.DetectPublicHost(ctx, nil, s.httpClient)
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, err.Error())
		return
	}

	curHost := strings.TrimSpace(s.store.Config().PublicHost)
	shouldApply := (body.Apply != nil && *body.Apply) || curHost == "" || curHost == "203.0.113.10"
	applied := false
	if shouldApply && detected.PublicHost != "" {
		if err := s.store.UpdateNetwork(detected.PublicHost, "", 0); err != nil {
			writeError(w, http.StatusInternalServerError, err.Error())
			return
		}
		applied = true
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"public_host": detected.PublicHost,
		"wan_ip":      detected.WANIP,
		"ddns_domain": detected.DDNSDomain,
		"source":      detected.Source,
		"applied":     applied,
	})
}

func (s *Server) handleGetLogs(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"lines": s.logs.Recent(),
	})
}

func (s *Server) handleCheckUpdates(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.runtime.ReleaseCheckURL, nil)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"current_version": s.runtime.Version,
			"error":           err.Error(),
		})
		return
	}
	req.Header.Set("User-Agent", "QUICTT-Server/"+s.runtime.Version)
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := s.httpClient.Do(req)
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"current_version":  s.runtime.Version,
			"update_available": false,
			"error":            "release check unreachable: " + err.Error(),
		})
		return
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		writeJSON(w, http.StatusOK, map[string]any{
			"current_version":  s.runtime.Version,
			"latest_version":   "",
			"update_available": false,
			"message":          "no published releases found yet",
		})
		return
	}
	if resp.StatusCode >= 400 {
		writeJSON(w, http.StatusOK, map[string]any{
			"current_version":  s.runtime.Version,
			"update_available": false,
			"error":            "GitHub API returned status " + resp.Status,
		})
		return
	}

	var release struct {
		TagName     string `json:"tag_name"`
		HTMLURL     string `json:"html_url"`
		PublishedAt string `json:"published_at"`
		Body        string `json:"body"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&release); err != nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"current_version":  s.runtime.Version,
			"update_available": false,
			"error":            err.Error(),
		})
		return
	}

	curNorm := strings.TrimPrefix(s.runtime.Version, "v")
	latestNorm := strings.TrimPrefix(release.TagName, "v")
	updateAvailable := release.TagName != "" && s.runtime.Version != "dev" && curNorm != latestNorm

	writeJSON(w, http.StatusOK, map[string]any{
		"current_version":  s.runtime.Version,
		"latest_version":   release.TagName,
		"update_available": updateAvailable,
		"can_self_update":  canSelfUpdateEntware(),
		"release_url":      release.HTMLURL,
		"published_at":     release.PublishedAt,
		"notes":            release.Body,
	})
}

func decodeJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(dst); err != nil {
		return errors.New("invalid JSON payload")
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
