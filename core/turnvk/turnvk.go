// Package turnvk turns a VK Calls join link (or a user-supplied VK access token)
// into RFC 5766 TURN credentials. It is an isolated, opt-in TurnCredentialsProvider:
// it never solves captchas, never stores secrets and never talks to any service
// other than the public VK Calls endpoints.
package turnvk

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	neturl "net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/EndlessAstro/QUICTT/core/transport"
)

const (
	// DefaultAPIVersion is the VK API version used for token mode.
	DefaultAPIVersion = "5.285"
	// DefaultVKMeAPIVersion is the version used by the anonymous (hash) flow.
	DefaultVKMeAPIVersion = "5.276"

	vkAppClientID     = "6287487"
	vkConnectClientID = "8093730"
	okApplicationKey  = "CGMMEJLGDIHBABABA"

	defaultVKAPIBase  = "https://api.vk.ru"
	defaultVKMeBase   = "https://api.vk.me"
	defaultOKAPIBase  = "https://calls.okcdn.ru"
	defaultUserAgent  = "Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Mobile Safari/537.36"
	defaultMinSpacing = 250 * time.Millisecond
	maxResponseBytes  = 512 * 1024
)

// Config configures a VK Calls TURN provider. AccessToken and call links are
// mutually exclusive in practice: AccessToken enables token mode and takes
// precedence; otherwise at least one call link must be supplied.
type Config struct {
	// AccessToken is the user's own VK access token (WebView login). Enables
	// token mode: the provider creates a private call and issues one credential
	// set per stream.
	AccessToken string
	// CallLink is a VK call link (https://vk.com/call/join/<hash>) or a raw hash.
	// Enables anonymous hash mode. It may contain several links separated by
	// newlines, commas or semicolons.
	CallLink string
	// CallLinks is an optional slice form of CallLink. Links are deduplicated.
	// Multiple links let the stream pool spread relay allocations across calls
	// and fall back when one call is exhausted or captcha-protected.
	CallLinks []string
	// Teams enables the anonymous VK Teams (VK WorkSpace) guest flow: the
	// provider registers a guest, creates its own call and reads TURN
	// credentials from the response. No VK account, token or call link needed.
	// It is also selected automatically when a link equals VKTeamsMarker.
	Teams bool
	// TeamsBase overrides the VK Teams API base URL (tests).
	TeamsBase string
	// TeamsOKBase overrides the OK Calls endpoint used by the Teams flow (tests).
	TeamsOKBase string

	// UserAgent overrides the HTTP User-Agent.
	UserAgent string
	// HTTPClient overrides the HTTP client (tests, custom transports).
	HTTPClient *http.Client
	// MinSpacing throttles requests to VK (flood-control protection).
	MinSpacing time.Duration

	// Endpoint overrides (used by tests).
	VKAPIBase   string
	VKMeBase    string
	OKAPIBase   string
	APIVersion  string
	VKMeVersion string
	// AllowInsecureHTTP permits http:// endpoint overrides. Never enable outside tests.
	AllowInsecureHTTP bool
	// Now overrides the clock (tests).
	Now func() time.Time
}

// APIError is a typed VK/OK API failure. Secrets are never included in Error().
type APIError struct {
	Method      string
	Code        int
	Message     string
	CaptchaSid  string
	CaptchaImg  string
	RedirectURI string
}

func (e *APIError) Error() string {
	if e.IsCaptcha() {
		return fmt.Sprintf("vk: %s требует капчу — откройте WebView и войдите в VK (автоматическое решение капчи отключено)", e.Method)
	}
	if e.Message == "" {
		return fmt.Sprintf("vk: %s error %d", e.Method, e.Code)
	}
	return fmt.Sprintf("vk: %s error %d: %s", e.Method, e.Code, e.Message)
}

// IsCaptcha reports whether VK asked for a human captcha.
func (e *APIError) IsCaptcha() bool {
	if e == nil {
		return false
	}
	if e.Code == 14 || e.RedirectURI != "" {
		return true
	}
	return strings.Contains(strings.ToLower(e.Message), "captcha")
}

// IsFlood reports whether VK applied a flood/rate limit.
func (e *APIError) IsFlood() bool {
	if e == nil {
		return false
	}
	switch e.Code {
	case 6, 9, 29:
		return true
	}
	return strings.Contains(strings.ToLower(e.Message), "flood") ||
		strings.Contains(strings.ToLower(e.Message), "rate limit")
}

// IsCaptcha reports whether err is or wraps a VK captcha challenge.
func IsCaptcha(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.IsCaptcha()
}

// IsFlood reports whether err is or wraps a VK flood/rate limit.
func IsFlood(err error) bool {
	var apiErr *APIError
	return errors.As(err, &apiErr) && apiErr.IsFlood()
}

// Provider implements transport.MultiTurnCredentialsProvider for VK Calls.
type Provider struct {
	cfg Config
	now func() time.Time

	gateMu   sync.Mutex
	lastCall time.Time

	floodMu  sync.Mutex
	floodFor time.Duration
	floodAt  time.Time

	callMu         sync.Mutex
	callToken      string
	apiBaseURL     string
	conversationID string

	hashMu     sync.Mutex
	hashes     []string
	hashHealth []hashHealth

	teams            bool
	teamsPost        teamsPostFunc
	teamsMu          sync.Mutex
	teamsLastFetch   time.Time
	teamsLockedUntil time.Time
	teamsRecent      []time.Time
	teamsCache       map[int]teamsCacheEntry

	// VK disabled anonymous call previews/joins ("error 960: anonymous calls
	// are disabled"), which kills hash mode. When that is detected the provider
	// falls back to the self-minting VK Teams flow and skips dead hash links
	// for a while.
	anonMu           sync.Mutex
	anonDisabledTill time.Time
}

type hashHealth struct {
	failures      int
	cooldownUntil time.Time
}

var _ transport.MultiTurnCredentialsProvider = (*Provider)(nil)

// New validates cfg and returns a lazy provider. No network calls happen here.
func New(cfg Config) (*Provider, error) {
	cfg.AccessToken = strings.TrimSpace(cfg.AccessToken)
	cfg.CallLink = strings.TrimSpace(cfg.CallLink)
	teams := isTeamsConfig(cfg)
	if !teams && cfg.AccessToken == "" && cfg.CallLink == "" && len(cfg.CallLinks) == 0 {
		return nil, errors.New("turnvk: нужен VK access token, ссылка на звонок или режим VK Teams")
	}
	if cfg.UserAgent == "" {
		cfg.UserAgent = defaultUserAgent
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 20 * time.Second}
	}
	if cfg.MinSpacing <= 0 {
		cfg.MinSpacing = defaultMinSpacing
	}
	if cfg.VKAPIBase == "" {
		cfg.VKAPIBase = defaultVKAPIBase
	}
	if cfg.VKMeBase == "" {
		cfg.VKMeBase = defaultVKMeBase
	}
	if cfg.OKAPIBase == "" {
		cfg.OKAPIBase = defaultOKAPIBase
	}
	if cfg.TeamsBase == "" {
		cfg.TeamsBase = defaultTeamsBase
	}
	if cfg.TeamsOKBase == "" {
		cfg.TeamsOKBase = defaultTeamsOKBase
	}
	if cfg.APIVersion == "" {
		cfg.APIVersion = DefaultAPIVersion
	}
	if cfg.VKMeVersion == "" {
		cfg.VKMeVersion = DefaultVKMeAPIVersion
	}
	p := &Provider{cfg: cfg, now: cfg.Now}
	if p.now == nil {
		p.now = time.Now
	}
	// The VK Teams client is always initialized: it is the automatic fallback
	// when VK refuses anonymous joins in hash mode.
	p.teamsPost = newTeamsPostClient(cfg.UserAgent, cfg.HTTPClient)
	if teams {
		p.teams = true
	} else if cfg.AccessToken == "" {
		hashes, err := collectCallHashes(cfg)
		if err != nil {
			return nil, err
		}
		if len(hashes) == 0 {
			return nil, errors.New("turnvk: нужен хотя бы один хеш звонка VK")
		}
		p.hashes = hashes
		p.hashHealth = make([]hashHealth, len(hashes))
	}
	return p, nil
}

// collectCallHashes normalizes, validates and deduplicates all configured
// links. Only hashes are retained, so call links never appear in errors.
func collectCallHashes(cfg Config) ([]string, error) {
	raw := append([]string(nil), cfg.CallLinks...)
	if cfg.CallLink != "" {
		raw = append(raw, cfg.CallLink)
	}
	seen := make(map[string]struct{}, len(raw))
	hashes := make([]string, 0, len(raw))
	for _, item := range raw {
		for _, part := range splitCallLinks(item) {
			hash, err := NormalizeCallLink(part)
			if err != nil {
				return nil, err
			}
			if _, dup := seen[hash]; dup {
				continue
			}
			seen[hash] = struct{}{}
			hashes = append(hashes, hash)
		}
	}
	return hashes, nil
}

func splitCallLinks(raw string) []string {
	return strings.FieldsFunc(raw, func(r rune) bool {
		switch r {
		case '\r', '\n', ',', ';':
			return true
		default:
			return false
		}
	})
}

// GetCredentials implements transport.TurnCredentialsProvider.
func (p *Provider) GetCredentials(ctx context.Context) (transport.TurnCredentials, error) {
	return p.GetCredentialsForStream(ctx, 1)
}

// GetCredentialsForStream issues an independent credential set for one stream.
// VK aggressively limits parallel allocations on a single credential, so the
// stream pool must ask for a fresh set per stream. With multiple call links the
// initial link is chosen round-robin by stream ID; a dead or captcha-protected
// call is temporarily skipped and the next link is tried.
func (p *Provider) GetCredentialsForStream(ctx context.Context, streamID int) (transport.TurnCredentials, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if streamID <= 0 {
		streamID = 1
	}
	if p.teams {
		return p.teamsFlow(ctx, streamID)
	}
	if p.cfg.AccessToken != "" {
		return p.tokenFlow(ctx)
	}
	// Hash mode is dead while VK rejects anonymous call previews. Skip the dead
	// links and mint credentials through VK Teams instead.
	if p.anonymousDisabled() {
		return p.teamsFlow(ctx, streamID)
	}
	indexes := p.orderedHashIndexes(streamID)
	if len(indexes) == 0 {
		return transport.TurnCredentials{}, errors.New("turnvk: не задан хеш звонка VK")
	}
	errs := make([]error, 0, len(indexes))
	for _, idx := range indexes {
		creds, err := p.hashFlow(ctx, p.hashes[idx])
		if err == nil {
			p.noteHashSuccess(idx)
			return creds, nil
		}
		if ctx.Err() != nil {
			return transport.TurnCredentials{}, ctx.Err()
		}
		if IsFlood(err) {
			// Flood control is global: trying the remaining links only burns
			// the cooldown budget and can escalate the restriction.
			return transport.TurnCredentials{}, fmt.Errorf("turnvk: VK flood-control, повторите позже: %w", err)
		}
		if isAnonymousCallsDisabled(err) {
			// VK disabled anonymous call previews: hashes can never work until
			// VK changes its mind, but VK Teams self-minting still does.
			p.markAnonymousDisabled()
			return p.teamsFlow(ctx, streamID)
		}
		p.noteHashFailure(idx, err)
		errs = append(errs, fmt.Errorf("turnvk: VK-ссылка #%d: %w", idx+1, err))
	}
	if len(errs) == 1 {
		return transport.TurnCredentials{}, errs[0]
	}
	return transport.TurnCredentials{}, fmt.Errorf("turnvk: ни одна из %d VK-ссылок не выдала TURN-учётки: %w", len(errs), errors.Join(errs...))
}

// anonymousDisabled reports whether hash mode is known to be rejected by VK.
func (p *Provider) anonymousDisabled() bool {
	p.anonMu.Lock()
	defer p.anonMu.Unlock()
	return p.anonDisabledTill.After(p.now())
}

// markAnonymousDisabled remembers that VK rejects anonymous call joins. A
// moderate cooldown avoids hammering dead endpoints while still allowing a
// retry if VK re-enables the feature.
func (p *Provider) markAnonymousDisabled() {
	p.anonMu.Lock()
	p.anonDisabledTill = p.now().Add(30 * time.Minute)
	p.anonMu.Unlock()
}

// isAnonymousCallsDisabled detects VK error 960 "Call requires auth: anonymous
// calls are disabled", both as a typed APIError and as wrapped text.
func isAnonymousCallsDisabled(err error) bool {
	if err == nil {
		return false
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Code == 960 {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "anonymous calls are disabled") ||
		(strings.Contains(msg, "error 960") && strings.Contains(msg, "call requires auth"))
}

// orderedHashIndexes rotates the configured calls by stream ID and puts
// cooling links at the end. If every link is cooling they are still tried, so
// the pool can recover without restarting the client.
func (p *Provider) orderedHashIndexes(streamID int) []int {
	p.hashMu.Lock()
	defer p.hashMu.Unlock()
	n := len(p.hashes)
	if n == 0 {
		return nil
	}
	start := (streamID - 1) % n
	now := p.now()
	ready := make([]int, 0, n)
	cooling := make([]int, 0, n)
	for off := 0; off < n; off++ {
		idx := (start + off) % n
		if p.hashHealth[idx].cooldownUntil.After(now) {
			cooling = append(cooling, idx)
		} else {
			ready = append(ready, idx)
		}
	}
	return append(ready, cooling...)
}

func (p *Provider) noteHashSuccess(idx int) {
	p.hashMu.Lock()
	if idx >= 0 && idx < len(p.hashHealth) {
		p.hashHealth[idx] = hashHealth{}
	}
	p.hashMu.Unlock()
}

func (p *Provider) noteHashFailure(idx int, err error) {
	if idx < 0 {
		return
	}
	wait := 5 * time.Minute
	if !IsCaptcha(err) {
		wait = 30 * time.Second
	}
	p.hashMu.Lock()
	if idx < len(p.hashHealth) {
		st := &p.hashHealth[idx]
		st.failures++
		if !IsCaptcha(err) {
			wait = 30 * time.Second << min(st.failures-1, 4)
			if wait > 5*time.Minute {
				wait = 5 * time.Minute
			}
		}
		st.cooldownUntil = p.now().Add(wait)
	}
	p.hashMu.Unlock()
}

func (p *Provider) tokenFlow(ctx context.Context) (transport.TurnCredentials, error) {
	callToken, apiBase, conversationID, err := p.ensureCall(ctx)
	if err != nil {
		return transport.TurnCredentials{}, err
	}
	sessionKey, err := p.openOKSession(ctx, apiBase, callToken, 3)
	if err != nil {
		return transport.TurnCredentials{}, err
	}
	form := neturl.Values{
		"conversationId":  {conversationID},
		"method":          {"vchat.getConversationParams"},
		"format":          {"JSON"},
		"application_key": {okApplicationKey},
		"session_key":     {sessionKey},
	}
	raw, err := p.okCall(ctx, apiBase, form)
	if err != nil {
		return transport.TurnCredentials{}, err
	}
	return parseTurnCredentials(raw, p.now())
}

func (p *Provider) ensureCall(ctx context.Context) (string, string, string, error) {
	p.callMu.Lock()
	defer p.callMu.Unlock()
	if p.callToken != "" && p.apiBaseURL != "" && p.conversationID != "" {
		return p.callToken, p.apiBaseURL, p.conversationID, nil
	}

	callToken, apiBase, err := p.getCallToken(ctx)
	if err != nil {
		return "", "", "", err
	}
	conversationID := randomHex(16)
	sessionKey, err := p.openOKSession(ctx, apiBase, callToken, 3)
	if err != nil {
		return "", "", "", err
	}

	payload := fmt.Sprintf(`{"is_video":true,"with_join_link":true,"join_by_link":true,"community_user_id":0,"caller_app_id":%s}`, vkAppClientID)
	form := neturl.Values{
		"conversationId":         {conversationID},
		"isVideo":                {"true"},
		"protocolVersion":        {"5"},
		"createJoinLink":         {"true"},
		"payload":                {payload},
		"onlyAdminCanShareMovie": {"false"},
		"externalIds":            {""},
		"method":                 {"vchat.startConversation"},
		"format":                 {"JSON"},
		"application_key":        {okApplicationKey},
		"session_key":            {sessionKey},
	}
	if _, err := p.okCall(ctx, apiBase, form); err != nil {
		return "", "", "", err
	}
	p.callToken = callToken
	p.apiBaseURL = apiBase
	p.conversationID = conversationID
	return p.callToken, p.apiBaseURL, p.conversationID, nil
}

func (p *Provider) getCallToken(ctx context.Context) (string, string, error) {
	query := neturl.Values{
		"v":         {p.cfg.APIVersion},
		"client_id": {vkAppClientID},
	}
	form := neturl.Values{
		"env":          {"production"},
		"access_token": {p.cfg.AccessToken},
	}
	raw, err := p.vkCall(ctx, p.cfg.VKAPIBase, "/method/messages.getCallToken", query, form)
	if err != nil {
		return "", "", err
	}
	callToken := lookupString(raw, "token")
	if callToken == "" {
		return "", "", errors.New("turnvk: messages.getCallToken не вернул token")
	}
	apiBase := lookupString(raw, "api_base_url")
	if apiBase == "" {
		apiBase = strings.TrimRight(p.cfg.OKAPIBase, "/") + "/fb.do"
	}
	if err := validateAPIBase(apiBase, p.cfg.AllowInsecureHTTP); err != nil {
		return "", "", err
	}
	return callToken, apiBase, nil
}

func (p *Provider) openOKSession(ctx context.Context, apiBase, callToken string, version int) (string, error) {
	deviceID := randomHex(16)
	sessionData, _ := json.Marshal(map[string]any{
		"auth_token":     callToken,
		"version":        version,
		"device_id":      deviceID,
		"client_version": "1.0.1",
	})
	form := neturl.Values{
		"session_data":             {string(sessionData)},
		"device_id":                {deviceID},
		"verification_supported":   {"true"},
		"verification_supported_v": {"1"},
		"client":                   {"test"},
		"gen_token":                {"true"},
		"method":                   {"auth.anonymLogin"},
		"format":                   {"JSON"},
		"application_key":          {okApplicationKey},
	}
	raw, err := p.okCall(ctx, apiBase, form)
	if err != nil {
		return "", err
	}
	sessionKey := lookupString(raw, "session_key")
	if sessionKey == "" {
		return "", errors.New("turnvk: auth.anonymLogin не вернул session_key")
	}
	return sessionKey, nil
}

// hashFlow is the anonymous "join by link" path. It needs no VK login, but VK
// may answer with a captcha; in that case the caller must use token mode.
func (p *Provider) hashFlow(ctx context.Context, callHash string) (transport.TurnCredentials, error) {
	if callHash == "" {
		return transport.TurnCredentials{}, errors.New("turnvk: не задан хеш звонка VK")
	}
	deviceID := randomHex(16)
	name := randomName()
	linkURL := "https://vk.ru/call/join/" + callHash

	step1 := neturl.Values{
		"v":          {p.cfg.VKMeVersion},
		"client_id":  {vkConnectClientID},
		"link":       {linkURL},
		"device_id":  {deviceID},
		"anonymName": {name},
		"lang":       {"en"},
	}
	raw1, err := p.vkMeCall(ctx, "/method/auth.getAnonymToken", step1)
	if err != nil {
		return transport.TurnCredentials{}, err
	}
	anonymousToken := lookupString(raw1, "token")
	if anonymousToken == "" {
		return transport.TurnCredentials{}, errors.New("turnvk: auth.getAnonymToken не вернул token")
	}

	step2 := neturl.Values{
		"v":               {p.cfg.VKMeVersion},
		"anonymous_token": {anonymousToken},
		"device_id":       {deviceID},
		"extended":        {"1"},
		"fields":          {"first_name,last_name,photo_200"},
		"lang":            {"en"},
		"link":            {linkURL},
	}
	raw2, err := p.vkMeCall(ctx, "/method/messages.getCallPreview", step2)
	if err != nil {
		return transport.TurnCredentials{}, err
	}
	userID := lookupNumber(raw2, "user_id")
	secret := lookupString(raw2, "secret")
	if userID == 0 || secret == "" {
		return transport.TurnCredentials{}, errors.New("turnvk: messages.getCallPreview не вернул user_id/secret")
	}

	step3 := neturl.Values{
		"v":               {p.cfg.VKMeVersion},
		"anonymous_token": {anonymousToken},
		"device_id":       {deviceID},
		"link":            {linkURL},
		"name":            {name},
		"user_id":         {strconv.FormatInt(userID, 10)},
		"secret":          {secret},
		"lang":            {"en"},
	}
	raw3, err := p.vkMeCall(ctx, "/method/messages.getAnonymCallToken", step3)
	if err != nil {
		return transport.TurnCredentials{}, err
	}
	okToken := lookupString(raw3, "token")
	if okToken == "" {
		return transport.TurnCredentials{}, errors.New("turnvk: messages.getAnonymCallToken не вернул token")
	}

	apiBase := strings.TrimRight(p.cfg.OKAPIBase, "/") + "/fb.do"
	sessionKey, err := p.openOKSession(ctx, apiBase, okToken, 2)
	if err != nil {
		return transport.TurnCredentials{}, err
	}

	joinForm := neturl.Values{
		"joinLink":        {callHash},
		"isVideo":         {"false"},
		"protocolVersion": {"5"},
		"anonymToken":     {okToken},
		"method":          {"vchat.joinConversationByLink"},
		"format":          {"JSON"},
		"application_key": {okApplicationKey},
		"session_key":     {sessionKey},
	}
	raw5, err := p.okCall(ctx, apiBase, joinForm)
	if err != nil {
		return transport.TurnCredentials{}, err
	}
	return parseTurnCredentials(raw5, p.now())
}

// vkCall performs a VK API request and unwraps the "response" object.
func (p *Provider) vkCall(ctx context.Context, base, path string, query, form neturl.Values) (map[string]any, error) {
	raw, err := p.doJSON(ctx, base, path, query, form, path, false)
	if err != nil {
		return nil, err
	}
	if resp, ok := raw["response"].(map[string]any); ok {
		return resp, nil
	}
	return raw, nil
}

func (p *Provider) vkMeCall(ctx context.Context, path string, query neturl.Values) (map[string]any, error) {
	return p.vkCall(ctx, p.cfg.VKMeBase, path, query, nil)
}

// okCall performs a Calls (OK) API request. Credentials responses keep their
// payload at the top level, so the raw object is returned.
func (p *Provider) okCall(ctx context.Context, endpoint string, form neturl.Values) (map[string]any, error) {
	raw, err := p.doJSON(ctx, endpoint, "", nil, form, "calls", true)
	if err != nil {
		return nil, err
	}
	return raw, nil
}

func (p *Provider) doJSON(ctx context.Context, base, path string, query, form neturl.Values, method string, fullEndpoint bool) (map[string]any, error) {
	if err := p.waitCooldown(ctx); err != nil {
		return nil, err
	}
	if err := p.waitGate(ctx); err != nil {
		return nil, err
	}
	endpoint := base
	if !fullEndpoint {
		endpoint = strings.TrimRight(base, "/") + path
	}
	if len(query) > 0 {
		sep := "?"
		if strings.Contains(endpoint, "?") {
			sep = "&"
		}
		endpoint += sep + query.Encode()
	}
	var body io.Reader
	if len(form) > 0 {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, body)
	if err != nil {
		return nil, fmt.Errorf("turnvk: request: %w", err)
	}
	req.Header.Set("User-Agent", p.cfg.UserAgent)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("Origin", "https://vk.com")
	req.Header.Set("Referer", "https://vk.com/")
	if len(form) > 0 {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := p.cfg.HTTPClient.Do(req)
	if err != nil {
		// net/url.Error embeds the full request URL, which may contain the VK
		// call link (hash). Keep only the transport error so no link leaks
		// into logs or error strings.
		if urlErr, ok := err.(*neturl.Error); ok {
			err = urlErr.Err
		}
		return nil, fmt.Errorf("turnvk: %s: %w", method, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return nil, fmt.Errorf("turnvk: read %s: %w", method, err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("turnvk: %s: HTTP %d, некорректный JSON", method, resp.StatusCode)
	}
	if errObj, ok := raw["error"]; ok {
		apiErr := parseAPIError(errObj, method)
		if apiErr.IsFlood() {
			p.noteFlood()
		} else {
			p.noteSuccess()
		}
		return nil, apiErr
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("turnvk: %s: HTTP %d", method, resp.StatusCode)
	}
	p.noteSuccess()
	return raw, nil
}

// noteFlood applies exponential backoff after VK flood-control errors so
// parallel streams stop hammering the API.
func (p *Provider) noteFlood() {
	p.floodMu.Lock()
	defer p.floodMu.Unlock()
	if p.floodFor <= 0 {
		p.floodFor = 2 * time.Second
	} else {
		p.floodFor *= 2
	}
	if p.floodFor > time.Minute {
		p.floodFor = time.Minute
	}
	p.floodAt = p.now().Add(p.floodFor)
}

func (p *Provider) noteSuccess() {
	p.floodMu.Lock()
	p.floodFor = 0
	p.floodAt = time.Time{}
	p.floodMu.Unlock()
}

func (p *Provider) waitCooldown(ctx context.Context) error {
	p.floodMu.Lock()
	wait := p.floodAt.Sub(p.now())
	p.floodMu.Unlock()
	if wait <= 0 {
		return nil
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (p *Provider) waitGate(ctx context.Context) error {
	p.gateMu.Lock()
	now := p.now()
	wait := p.lastCall.Add(p.cfg.MinSpacing).Sub(now)
	if wait <= 0 {
		p.lastCall = now
		p.gateMu.Unlock()
		return nil
	}
	p.lastCall = now.Add(wait)
	p.gateMu.Unlock()

	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func parseAPIError(value any, method string) *APIError {
	errObj, ok := value.(map[string]any)
	if !ok {
		return &APIError{Method: method, Message: fmt.Sprint(value)}
	}
	e := &APIError{Method: method}
	if code, ok := toFloat(errObj["error_code"]); ok {
		e.Code = int(code)
	}
	e.Message, _ = errObj["error_msg"].(string)
	e.CaptchaSid, _ = errObj["captcha_sid"].(string)
	e.CaptchaImg, _ = errObj["captcha_img"].(string)
	e.RedirectURI, _ = errObj["redirect_uri"].(string)
	return e
}

// NormalizeCallLink extracts a hash from a full VK call link or accepts a raw hash.
func NormalizeCallLink(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("turnvk: пустая ссылка на звонок VK")
	}
	const marker = "/call/join/"
	if idx := strings.Index(strings.ToLower(s), marker); idx >= 0 {
		s = s[idx+len(marker):]
	} else if strings.Contains(s, "://") {
		return "", errors.New("turnvk: ссылка должна содержать /call/join/<hash>")
	}
	if idx := strings.IndexAny(s, "?#"); idx >= 0 {
		s = s[:idx]
	}
	s = strings.Trim(s, "/")
	if !callHashRe.MatchString(s) {
		return "", errors.New("turnvk: некорректный хеш звонка VK")
	}
	return s, nil
}

var callHashRe = regexp.MustCompile(`^[A-Za-z0-9_-]{3,128}$`)

func parseTurnCredentials(raw map[string]any, now time.Time) (transport.TurnCredentials, error) {
	turn := lookupMap(raw, "turn_server")
	if turn == nil {
		turn = firstMap(raw, "turn_servers")
	}
	if turn == nil {
		turn = firstMap(raw, "iceServers")
	}
	if turn == nil {
		return transport.TurnCredentials{}, errors.New("turnvk: ответ VK не содержит turn_server")
	}
	username := lookupString(turn, "username")
	password := lookupString(turn, "credential")
	if password == "" {
		password = lookupString(turn, "password")
	}
	if username == "" || password == "" {
		return transport.TurnCredentials{}, errors.New("turnvk: turn_server без username/credential")
	}
	rawURLs := lookupStrings(turn, "urls")
	if len(rawURLs) == 0 {
		if single := lookupString(turn, "url"); single != "" {
			rawURLs = []string{single}
		} else if single := lookupString(turn, "uri"); single != "" {
			rawURLs = []string{single}
		}
	}
	seen := make(map[string]struct{}, len(rawURLs))
	urls := make([]string, 0, len(rawURLs))
	for _, item := range rawURLs {
		addr, err := normalizeTurnAddress(item)
		if err != nil {
			continue
		}
		if _, dup := seen[addr]; dup {
			continue
		}
		seen[addr] = struct{}{}
		urls = append(urls, addr)
	}
	if len(urls) == 0 {
		return transport.TurnCredentials{}, errors.New("turnvk: turn_server не содержит валидных адресов")
	}
	ttl := lookupNumber(turn, "ttl")
	if ttl <= 0 {
		ttl = lookupNumber(turn, "lifetime")
	}
	if ttl <= 0 {
		ttl = 600
	}
	return transport.TurnCredentials{
		URLs:      urls,
		Username:  username,
		Password:  password,
		ExpiresAt: now.Add(time.Duration(ttl) * time.Second),
	}, nil
}

func normalizeTurnAddress(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("empty")
	}
	lower := strings.ToLower(s)
	for _, prefix := range []string{"turns://", "turn://", "turns:", "turn:"} {
		if strings.HasPrefix(lower, prefix) {
			s = s[len(prefix):]
			break
		}
	}
	if idx := strings.IndexAny(s, "?#"); idx >= 0 {
		s = s[:idx]
	}
	if at := strings.LastIndex(s, "@"); at >= 0 {
		s = s[at+1:]
	}
	s = strings.Trim(s, "/")
	if _, _, err := net.SplitHostPort(s); err != nil {
		return "", err
	}
	return s, nil
}

func validateAPIBase(raw string, allowInsecure bool) error {
	u, err := neturl.Parse(raw)
	if err != nil || u.Host == "" {
		return errors.New("turnvk: VK вернул некорректный api_base_url")
	}
	if u.User != nil {
		return errors.New("turnvk: api_base_url не должен содержать учётные данные")
	}
	if u.Scheme != "https" && !(allowInsecure && u.Scheme == "http") {
		return errors.New("turnvk: api_base_url должен использовать https")
	}
	host := strings.ToLower(u.Hostname())
	allowed := []string{"okcdn.ru", "vk.com", "vk.ru", "vk.me"}
	for _, suffix := range allowed {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return nil
		}
	}
	if allowInsecure {
		return nil
	}
	return fmt.Errorf("turnvk: недопустимый хост api_base_url %q", host)
}

func lookupMap(raw map[string]any, key string) map[string]any {
	if value, ok := raw[key]; ok {
		if m, ok := value.(map[string]any); ok {
			return m
		}
	}
	if resp, ok := raw["response"].(map[string]any); ok {
		if m, ok := resp[key].(map[string]any); ok {
			return m
		}
	}
	return nil
}

func firstMap(raw map[string]any, key string) map[string]any {
	value, ok := raw[key]
	if !ok {
		if resp, ok := raw["response"].(map[string]any); ok {
			value, ok = resp[key]
			if !ok {
				return nil
			}
		} else {
			return nil
		}
	}
	arr, ok := value.([]any)
	if !ok || len(arr) == 0 {
		return nil
	}
	m, _ := arr[0].(map[string]any)
	return m
}

func lookupString(raw map[string]any, key string) string {
	if value, ok := raw[key]; ok {
		if s, ok := value.(string); ok {
			return s
		}
	}
	if resp, ok := raw["response"].(map[string]any); ok {
		if s, ok := resp[key].(string); ok {
			return s
		}
	}
	return ""
}

func lookupStrings(raw map[string]any, key string) []string {
	value, ok := raw[key]
	if !ok {
		if resp, ok := raw["response"].(map[string]any); ok {
			value, ok = resp[key]
		}
	}
	switch v := value.(type) {
	case string:
		if v == "" {
			return nil
		}
		return []string{v}
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func lookupNumber(raw map[string]any, key string) int64 {
	value, ok := raw[key]
	if !ok {
		if resp, ok := raw["response"].(map[string]any); ok {
			value, ok = resp[key]
		}
	}
	if n, ok := toFloat(value); ok {
		return int64(n)
	}
	return 0
}

func toFloat(value any) (float64, bool) {
	switch v := value.(type) {
	case float64:
		return v, true
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case json.Number:
		f, err := v.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(v, 64)
		return f, err == nil
	}
	return 0, false
}

func randomHex(bytesLen int) string {
	buf := make([]byte, bytesLen)
	if _, err := rand.Read(buf); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(buf)
}

func randomName() string {
	buf := make([]byte, 3)
	_, _ = rand.Read(buf)
	n := 0
	for _, b := range buf {
		n = n*256 + int(b)
	}
	return fmt.Sprintf("User%d", n%900000+100000)
}
