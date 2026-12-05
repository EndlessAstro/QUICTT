package turnvk

// VK Teams (VK WorkSpace) guest flow: register an anonymous guest, create our
// own call in OK Calls and read TURN credentials from the response. It needs no
// VK account, no access token and no call link, so it works even when VK closes
// anonymous joins to user-created calls. Tokens, aimsid and passwords never
// appear in errors or logs.
//
// Chain:
//
//	auth/guest             -> token, sn
//	aim/startSession       -> aimsid
//	okcalls/getAuthToken   -> auth_token
//	auth.anonymLogin       -> session_key
//	vchat.startConversation -> join_link + turn_server {urls, username, credential}

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	neturl "net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/EndlessAstro/QUICTT/core/transport"
)

const (
	// VKTeamsMarker is the pseudo call hash that selects the anonymous VK Teams
	// flow. It fits the regular call-hash grammar, so it can travel inside
	// quictt:// profiles, QR codes and the Web UI without a schema change.
	VKTeamsMarker = "vkteams"

	defaultTeamsBase   = "https://u.myteam.vmailru.net/api/v149"
	defaultTeamsOKBase = "https://calls.okcdn.ru/fb.do"

	teamsAppKey = "CIAPPDKGDIHBABABA"
	// After "zm" comes the letter l, not the digit 1.
	teamsWimKey    = "ic1zmlWFTdkiTnkL"
	teamsUserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

	teamsExpiryMargin     = 10 * time.Minute
	teamsMinInterval      = time.Second
	teamsRateLimitLockout = time.Minute
	teamsAttempts         = 3
	// Safety valve: never register guests in an endless loop.
	teamsBudgetWindow = 10 * time.Minute
	teamsBudget       = 20
	// Do not reuse stored credentials for longer than this even if VK says
	// they live for 8 hours: a dead relay must not stick around.
	teamsReuseMaxAge = 2 * time.Hour
	// One guest/call serves this many pool streams (qWDTT uses the same idea).
	teamsStreamsPerGuest = 9
	teamsFallbackTTL     = time.Hour
)

// teamsPostFunc performs one VK Teams HTTP POST and returns the parsed JSON and
// the server Date header (used to correct the local clock).
type teamsPostFunc func(ctx context.Context, endpoint, contentType, body string, headers map[string]string) (map[string]any, string, error)

type teamsCacheEntry struct {
	creds  transport.TurnCredentials
	minted time.Time
}

// TeamsOptions configures a one-off VK Teams call mint (used by the Web UI to
// generate a fresh call link for QR provisioning).
type TeamsOptions struct {
	UserAgent  string
	HTTPClient *http.Client
	TeamsBase  string
	OKBase     string
	Now        func() time.Time
	// MinInterval throttles concurrent mints (default 2s).
	MinInterval time.Duration
}

// TeamsCall is a freshly created anonymous VK Teams call.
type TeamsCall struct {
	// JoinLink is the raw call hash (or a full join link if VK changes shape).
	JoinLink    string
	Credentials transport.TurnCredentials
	ExpiresAt   time.Time
}

var (
	teamsMintMu   sync.Mutex
	teamsMintLast time.Time
)

// MintTeamsCall registers a guest and creates one call, returning its join hash
// and TURN credentials. Callers that only need a hash for QR provisioning must
// not expose Credentials.
func MintTeamsCall(ctx context.Context, opts TeamsOptions) (TeamsCall, error) {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	minInterval := opts.MinInterval
	if minInterval <= 0 {
		minInterval = 2 * time.Second
	}
	teamsMintMu.Lock()
	wait := minInterval - time.Since(teamsMintLast)
	if wait > 0 {
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			teamsMintMu.Unlock()
			return TeamsCall{}, ctx.Err()
		case <-timer.C:
		}
	}
	teamsMintLast = time.Now()
	teamsMintMu.Unlock()

	post := newTeamsPostClient(opts.UserAgent, opts.HTTPClient)
	base := strings.TrimSpace(opts.TeamsBase)
	if base == "" {
		base = defaultTeamsBase
	}
	okBase := strings.TrimSpace(opts.OKBase)
	if okBase == "" {
		okBase = defaultTeamsOKBase
	}
	creds, joinLink, err := mintTeams(ctx, post, now, base, okBase)
	if err != nil {
		return TeamsCall{}, err
	}
	return TeamsCall{JoinLink: joinLink, Credentials: creds, ExpiresAt: creds.ExpiresAt}, nil
}

func isTeamsConfig(cfg Config) bool {
	if cfg.Teams {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(cfg.CallLink), VKTeamsMarker) {
		return true
	}
	for _, link := range cfg.CallLinks {
		if strings.EqualFold(strings.TrimSpace(link), VKTeamsMarker) {
			return true
		}
	}
	return false
}

// teamsFlow returns cached credentials per guest group, minting a new guest and
// call only when the group has no fresh entry.
func (p *Provider) teamsFlow(ctx context.Context, streamID int) (transport.TurnCredentials, error) {
	group := 0
	if streamID > 0 {
		group = (streamID - 1) / teamsStreamsPerGuest
	}

	p.teamsMu.Lock()
	defer p.teamsMu.Unlock()

	now := p.now()
	if entry, ok := p.teamsCache[group]; ok {
		if entry.creds.ExpiresAt.After(now.Add(teamsExpiryMargin)) && now.Sub(entry.minted) < teamsReuseMaxAge {
			return entry.creds, nil
		}
	}

	var lastErr error
	for attempt := 1; attempt <= teamsAttempts; attempt++ {
		if err := p.teamsWaitLocked(ctx, attempt); err != nil {
			return transport.TurnCredentials{}, err
		}
		creds, _, err := mintTeams(ctx, p.teamsPost, p.now, p.cfg.TeamsBase, p.cfg.TeamsOKBase)
		p.teamsLastFetch = p.now()
		p.teamsRecent = append(p.teamsRecent, p.teamsLastFetch)
		if err == nil {
			if p.teamsCache == nil {
				p.teamsCache = make(map[int]teamsCacheEntry)
			}
			p.teamsCache[group] = teamsCacheEntry{creds: creds, minted: p.now()}
			return creds, nil
		}
		lastErr = err
		if ctx.Err() != nil {
			break
		}
		if isTeamsRateLimit(err) {
			p.teamsLockedUntil = p.now().Add(teamsRateLimitLockout)
			break
		}
	}
	if lastErr == nil {
		lastErr = errors.New("VK Teams: не удалось получить TURN-учётки")
	}
	return transport.TurnCredentials{}, lastErr
}

// teamsWaitLocked enforces the registration budget and pacing. Called with
// teamsMu held, so guest registrations are strictly serialized.
func (p *Provider) teamsWaitLocked(ctx context.Context, attempt int) error {
	now := p.now()
	if left := p.teamsLockedUntil.Sub(now); left > 0 {
		return fmt.Errorf("VK Teams: пауза после rate limit ещё %v", left.Truncate(time.Second))
	}

	recent := p.teamsRecent[:0]
	for _, t := range p.teamsRecent {
		if now.Sub(t) < teamsBudgetWindow {
			recent = append(recent, t)
		}
	}
	p.teamsRecent = recent
	if len(p.teamsRecent) >= teamsBudget {
		return fmt.Errorf("VK Teams: слишком много регистраций (%d за %v), подождите", len(p.teamsRecent), teamsBudgetWindow)
	}

	wait := teamsMinInterval - now.Sub(p.teamsLastFetch)
	if attempt > 1 {
		wait = time.Duration(attempt-1) * time.Second
	}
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

func newTeamsPostClient(userAgent string, client *http.Client) teamsPostFunc {
	if userAgent == "" {
		userAgent = teamsUserAgent
	}
	httpClient := client
	if httpClient == nil {
		jar, _ := cookiejar.New(nil)
		httpClient = &http.Client{Timeout: 20 * time.Second, Jar: jar}
	} else if httpClient.Jar == nil {
		clone := *httpClient
		jar, _ := cookiejar.New(nil)
		clone.Jar = jar
		httpClient = &clone
	}

	return func(ctx context.Context, endpoint, contentType, body string, headers map[string]string) (map[string]any, string, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(body))
		if err != nil {
			return nil, "", err
		}
		req.Header.Set("User-Agent", userAgent)
		req.Header.Set("Accept", "*/*")
		req.Header.Set("Content-Type", contentType)
		req.Header.Set("Origin", "https://myteam.mail.ru")
		req.Header.Set("Referer", "https://myteam.mail.ru/")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			if urlErr, ok := err.(*neturl.Error); ok {
				err = urlErr.Err
			}
			return nil, "", err
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if err != nil {
			return nil, "", err
		}
		var out map[string]any
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, resp.Header.Get("Date"), fmt.Errorf("HTTP %d, ответ не JSON", resp.StatusCode)
		}
		return out, resp.Header.Get("Date"), nil
	}
}

// mintTeams walks the whole guest -> call chain.
func mintTeams(ctx context.Context, post teamsPostFunc, now func() time.Time, base, okBase string) (transport.TurnCredentials, string, error) {
	if post == nil {
		return transport.TurnCredentials{}, "", errors.New("VK Teams: HTTP-клиент не настроен")
	}
	base = strings.TrimRight(base, "/")
	deviceID := randomUUID()
	var serverDate string

	call := func(step, endpoint, contentType, body string, headers map[string]string) (map[string]any, error) {
		resp, date, err := post(ctx, endpoint, contentType, body, headers)
		if err != nil {
			return nil, fmt.Errorf("VK Teams %s: %w", step, err)
		}
		if date != "" {
			serverDate = date
		}
		return resp, nil
	}
	postJSON := func(step, path string, payload any) (map[string]any, error) {
		body, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("VK Teams %s: %w", step, err)
		}
		return call(step, base+path, "application/json", string(body), nil)
	}
	postForm := func(step, endpoint string, form neturl.Values, headers map[string]string) (map[string]any, error) {
		return call(step, endpoint, "application/x-www-form-urlencoded", form.Encode(), headers)
	}
	need := func(step string, resp map[string]any, key string) (string, error) {
		if v, ok := teamsFind(resp, key).(string); ok && v != "" {
			return v, nil
		}
		return "", fmt.Errorf("VK Teams %s: в ответе нет %s (%s)", step, key, teamsErrorSummary(resp))
	}

	// 1. Guest registration.
	resp, err := postJSON("guest", "/rapi/auth/guest", map[string]any{
		"reqId":  fmt.Sprintf("78200-%d", now().Unix()),
		"params": map[string]any{"name": randomName(), "scopes": []string{"calls/probe"}},
	})
	if err != nil {
		return transport.TurnCredentials{}, "", err
	}
	guestToken, err := need("guest", resp, "token")
	if err != nil {
		return transport.TurnCredentials{}, "", err
	}
	sn, err := need("guest", resp, "sn")
	if err != nil {
		return transport.TurnCredentials{}, "", err
	}

	// 2. Session.
	resp, err = postForm("startSession", base+"/wim/aim/startSession", neturl.Values{
		"ts":             {strconv.FormatInt(now().Unix(), 10)},
		"a":              {guestToken},
		"userSn":         {sn},
		"k":              {teamsWimKey},
		"view":           {"online"},
		"clientName":     {"webVKTeams"},
		"language":       {"en-US"},
		"deviceId":       {deviceID},
		"sessionTimeout": {"2592000"},
		"assertCaps":     {"094613584C7F11D18222444553540000,0946135C4C7F11D18222444553540000"},
		"events":         {"myInfo,presence,webrtcMsg"},
	}, nil)
	if err != nil {
		return transport.TurnCredentials{}, "", err
	}
	aimsid, err := need("startSession", resp, "aimsid")
	if err != nil {
		return transport.TurnCredentials{}, "", err
	}

	// 3. Calls platform token.
	resp, err = postJSON("getAuthToken", "/rapi/okcalls/getAuthToken", map[string]any{
		"reqId":  fmt.Sprintf("10711-%d", now().Unix()),
		"aimsid": aimsid,
	})
	if err != nil {
		return transport.TurnCredentials{}, "", err
	}
	authToken, err := need("getAuthToken", resp, "token")
	if err != nil {
		return transport.TurnCredentials{}, "", err
	}

	// 4. Anonymous OK Calls login.
	sessionData, err := json.Marshal(map[string]any{
		"version":        3,
		"device_id":      deviceID,
		"client_version": "1.1",
		"client_type":    "SDK_JS",
		"auth_token":     authToken,
	})
	if err != nil {
		return transport.TurnCredentials{}, "", fmt.Errorf("VK Teams anonymLogin: %w", err)
	}
	resp, err = postForm("anonymLogin", okBase, neturl.Values{
		"method":          {"auth.anonymLogin"},
		"application_key": {teamsAppKey},
		"format":          {"JSON"},
		"session_data":    {string(sessionData)},
	}, nil)
	if err != nil {
		return transport.TurnCredentials{}, "", err
	}
	sessionKey, err := need("anonymLogin", resp, "session_key")
	if err != nil {
		return transport.TurnCredentials{}, "", err
	}

	// 5. Own call.
	resp, err = postForm("startConversation", okBase, neturl.Values{
		"method":          {"vchat.startConversation"},
		"application_key": {teamsAppKey},
		"format":          {"JSON"},
		"session_key":     {sessionKey},
		"anonymToken":     {authToken},
		"conversationId":  {randomUUID()},
		"isVideo":         {"false"},
		"protocolVersion": {"6"},
		"createJoinLink":  {"true"},
	}, nil)
	if err != nil {
		return transport.TurnCredentials{}, "", err
	}

	turn, ok := teamsFind(resp, "turn_server").(map[string]any)
	if !ok {
		return transport.TurnCredentials{}, "", fmt.Errorf("VK Teams startConversation: в ответе нет turn_server (%s)", teamsErrorSummary(resp))
	}
	username, _ := turn["username"].(string)
	password, _ := turn["credential"].(string)
	if password == "" {
		password, _ = turn["password"].(string)
	}
	urls := teamsStringList(turn["urls"])
	if len(urls) == 0 {
		if single, _ := turn["url"].(string); single != "" {
			urls = []string{single}
		}
	}
	addresses := make([]string, 0, len(urls))
	seen := make(map[string]struct{}, len(urls))
	for _, item := range urls {
		addr, err := normalizeTurnAddress(item)
		if err != nil {
			continue
		}
		if _, dup := seen[addr]; dup {
			continue
		}
		seen[addr] = struct{}{}
		addresses = append(addresses, addr)
	}
	if username == "" || password == "" || len(addresses) == 0 {
		return transport.TurnCredentials{}, "", errors.New("VK Teams startConversation: неполный turn_server")
	}

	joinLink, _ := teamsFind(resp, "join_link").(string)
	creds := transport.TurnCredentials{
		URLs:      addresses,
		Username:  username,
		Password:  password,
		ExpiresAt: teamsExpiry(username, serverDate, now()),
	}
	return creds, joinLink, nil
}

// teamsExpiry reads the credential expiry from the leading unix timestamp of
// the username and corrects it with the server Date header.
func teamsExpiry(username, serverDate string, now time.Time) time.Time {
	fallback := now.Add(teamsFallbackTTL)
	head, _, _ := strings.Cut(username, ":")
	unix, err := strconv.ParseInt(head, 10, 64)
	if err != nil {
		return fallback
	}
	serverNow := now
	if t, err := http.ParseTime(serverDate); err == nil {
		serverNow = t
	}
	left := time.Unix(unix, 0).Sub(serverNow) - teamsExpiryMargin
	if left <= 0 || left > 48*time.Hour {
		return fallback
	}
	return now.Add(left)
}

// teamsFind returns the first non-empty value of key at any depth.
func teamsFind(node any, key string) any {
	switch v := node.(type) {
	case map[string]any:
		if found, ok := v[key]; ok && found != nil && found != "" {
			return found
		}
		for _, child := range v {
			if found := teamsFind(child, key); found != nil {
				return found
			}
		}
	case []any:
		for _, child := range v {
			if found := teamsFind(child, key); found != nil {
				return found
			}
		}
	}
	return nil
}

func teamsStringList(value any) []string {
	switch v := value.(type) {
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
		return out
	case []string:
		return append([]string(nil), v...)
	case string:
		if v == "" {
			return nil
		}
		return []string{v}
	}
	return nil
}

// teamsErrorSummary keeps only error codes/messages so no token leaks.
func teamsErrorSummary(resp map[string]any) string {
	parts := make([]string, 0, 3)
	for _, key := range []string{"error_code", "error_msg", "code", "statusCode", "statusText", "reason"} {
		switch v := teamsFind(resp, key).(type) {
		case string:
			if len(v) > 120 {
				v = v[:120]
			}
			parts = append(parts, key+"="+v)
		case float64:
			parts = append(parts, key+"="+strconv.FormatInt(int64(v), 10))
		}
	}
	if len(parts) == 0 {
		return "без кода ошибки"
	}
	return strings.Join(parts, ", ")
}

func isTeamsRateLimit(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "rate limit") || strings.Contains(msg, "too many") ||
		strings.Contains(msg, "flood")
}

func randomUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return randomHex(16)
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}
