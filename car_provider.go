package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	oauthStateTTL           = 15 * time.Minute
	defaultMaxErrorBackoff  = 15 * time.Minute
	defaultMaxRetryAfterCap = 30 * time.Minute
)

// CarState is the normalized vehicle telemetry model shared across all Car API
// providers (Volvo Energy API v2, Tesla Fleet API, etc.).
type CarState struct {
	Available               bool       `json:"available"`
	ChargerConnectionStatus string     `json:"charger_connection_status"`
	ChargingStatus          string     `json:"charging_status"`
	ChargingType            string     `json:"charging_type"`
	BatteryChargeLevel      *float64   `json:"battery_charge_level"`
	ElectricRangeKm         *int       `json:"electric_range_km"`
	ChargingPowerW          *float64   `json:"charging_power_w"`
	TargetSocPercent        *int       `json:"target_soc_percent"`
	EstimatedChargeMinutes  *int       `json:"estimated_charge_minutes"`
	ChargingCurrentLimitA   *int       `json:"charging_current_limit_a"`
	TokenExpiresAt          *time.Time `json:"token_expires_at,omitempty"`
	HasRefreshToken         bool       `json:"has_refresh_token"`
	PollMode                string     `json:"poll_mode,omitempty"`
	LastPollAt              *time.Time `json:"last_poll_at"`
	LastSuccessAt           *time.Time `json:"last_success_at"`
	LastError               string     `json:"last_error"`
}

// VolvoState is kept as a backward-compatible alias for CarState.
type VolvoState = CarState

// CarOAuthStatus describes safe (secret-free) OAuth2/token status for the UI.
type CarOAuthStatus struct {
	Configured      bool       `json:"configured"`
	HasClientCreds  bool       `json:"has_client_creds"`
	HasRefreshToken bool       `json:"has_refresh_token"`
	HasAccessToken  bool       `json:"has_access_token"`
	TokenExpiresAt  *time.Time `json:"token_expires_at,omitempty"`
	AuthEndpoint    string     `json:"auth_endpoint"`
	Scopes          string     `json:"scopes"`
}

// VolvoOAuthStatus is kept as a backward-compatible alias for CarOAuthStatus.
type VolvoOAuthStatus = CarOAuthStatus

// CarTelemeter abstracts read-only vehicle telemetry polling.
type CarTelemeter interface {
	ProviderID() string
	DisplayName() string
	PollOnce(ctx context.Context) (CarState, error)
	TriggerPoll()
	RunAdaptive(ctx context.Context, isHomeActive func() bool, onUpdate func(CarState))
}

// CarAccountManager abstracts OAuth2 login, direct access tokens, and logout.
type CarAccountManager interface {
	OAuthStatus() CarOAuthStatus
	BuildOAuthAuthURL(redirectURI string) (authURL string, state string, err error)
	ExchangeOAuthCode(ctx context.Context, rawInput, redirectURI, providedState string) error
	SaveDirectAccessToken(rawToken string) error
	ClearTokens() error
}

// CarProvider combines telemetry polling and account credential management.
type CarProvider interface {
	CarTelemeter
	CarAccountManager
}

// CarController abstracts charging actuation for the configured vehicle/wallbox.
type CarController interface {
	ApplyChargeLimit(ctx context.Context, limitW *float64, limitA *float64, active bool) (string, error)
}

// PowerMeter abstracts an optional local AC power meter (e.g. Shelly Pro 3EM).
type PowerMeter interface {
	PollOnce(ctx context.Context) (ShellyState, error)
	Run(ctx context.Context, onUpdate func(ShellyState))
}

// TelemetrySink abstracts downstream EMS publication (e.g. EEBUS SPINE bridge).
type TelemetrySink interface {
	ApplyTelemetry(t BridgeTelemetry) error
}

var (
	_ PowerMeter    = (*ShellyPoller)(nil)
	_ TelemetrySink = (*EEBUSBridge)(nil)
)

// ReadOnlyCarController documents that the active Car API is read-only.
type ReadOnlyCarController struct {
	ProviderName string
}

func (c ReadOnlyCarController) ApplyChargeLimit(_ context.Context, limitW *float64, limitA *float64, active bool) (string, error) {
	name := strings.TrimSpace(c.ProviderName)
	if name == "" {
		name = "Car API"
	}
	if !active {
		return fmt.Sprintf("Victron limit cleared (%s is read-only; no remote command sent)", name), nil
	}
	switch {
	case limitW != nil && limitA != nil:
		return fmt.Sprintf("Victron requested %.0f W / %.1f A (%s is read-only — pair a controllable wallbox to actuate)", *limitW, *limitA, name), nil
	case limitW != nil:
		return fmt.Sprintf("Victron requested %.0f W (%s is read-only — pair a controllable wallbox to actuate)", *limitW, name), nil
	case limitA != nil:
		return fmt.Sprintf("Victron requested %.1f A (%s is read-only — pair a controllable wallbox to actuate)", *limitA, name), nil
	default:
		return fmt.Sprintf("Victron sent load control update (%s is read-only)", name), nil
	}
}

// VolvoReadOnlyController documents that Volvo Energy API v2 is strictly
// read-only (no vehicle-side remote start/stop or current limit commands).
type VolvoReadOnlyController struct{}

func (VolvoReadOnlyController) ApplyChargeLimit(ctx context.Context, limitW *float64, limitA *float64, active bool) (string, error) {
	return ReadOnlyCarController{ProviderName: "Volvo Energy API v2"}.ApplyChargeLimit(ctx, limitW, limitA, active)
}

// apiHTTPStatusError captures HTTP status codes and optional Retry-After delays
// from upstream car APIs so adaptive polling can apply proper backoff.
type apiHTTPStatusError struct {
	StatusCode int
	RetryAfter time.Duration
	Message    string
}

func (e *apiHTTPStatusError) Error() string {
	return e.Message
}

func parseRetryAfter(val string) time.Duration {
	val = strings.TrimSpace(val)
	if val == "" {
		return 0
	}
	secs, err := strconv.Atoi(val)
	if err != nil || secs <= 0 {
		return 0
	}
	return time.Duration(secs) * time.Second
}

// computeBackoffInterval returns exponential backoff capped at maxBackoff,
// honoring Retry-After when longer (capped at defaultMaxRetryAfterCap).
func computeBackoffInterval(base time.Duration, consecutiveErrors int, retryAfter time.Duration, maxBackoff time.Duration) time.Duration {
	if base <= 0 {
		base = 20 * time.Second
	}
	if maxBackoff <= 0 {
		maxBackoff = defaultMaxErrorBackoff
	}
	if maxBackoff < base {
		maxBackoff = base
	}
	if consecutiveErrors <= 0 {
		if retryAfter > 0 {
			if retryAfter > defaultMaxRetryAfterCap {
				return defaultMaxRetryAfterCap
			}
			return retryAfter
		}
		return base
	}

	shift := consecutiveErrors - 1
	if shift > 6 {
		shift = 6
	}
	multiplier := int64(1) << shift
	var d time.Duration
	if int64(base) > int64(maxBackoff)/multiplier {
		d = maxBackoff
	} else {
		d = base * time.Duration(multiplier)
		if d > maxBackoff {
			d = maxBackoff
		}
	}

	if retryAfter > d {
		d = retryAfter
		if d > defaultMaxRetryAfterCap {
			d = defaultMaxRetryAfterCap
		}
	}
	return d
}

type carTokenFile struct {
	AccessToken      string    `json:"access_token,omitempty"`
	RefreshToken     string    `json:"refresh_token,omitempty"`
	TokenType        string    `json:"token_type,omitempty"`
	ExpiresAt        time.Time `json:"expires_at,omitempty"`
	UpdatedAt        time.Time `json:"updated_at,omitempty"`
	SourceRefreshTag string    `json:"source_refresh_tag,omitempty"`
}

// volvoTokenFile is kept as a backward-compatible alias for carTokenFile.
type volvoTokenFile = carTokenFile

type carOAuthResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	TokenType        string `json:"token_type"`
	ExpiresIn        int64  `json:"expires_in"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

type pendingOAuthSession struct {
	expiresAt time.Time
	verifier  string
}

type oauthStoreConfig struct {
	ProviderID       string
	DisplayName      string
	LogModule        string
	TokenFile        string
	TokenURL         string
	AuthEndpoint     string
	Scopes           string
	Audience         string
	ClientID         string
	ClientSecret     string
	EnvRefreshToken  string
	EnvAccessToken   string
	UseBasicAuth     bool
	HashRefreshSeed  bool
	IsConfiguredFunc func(hasAccess, hasRefresh, hasClient bool) bool
	OnTokenSaved     func()
}

// oauthTokenStore centralizes OAuth2 PKCE login, token refresh, rotation, and
// persistence across Car API providers.
//
// Locking invariants:
//   - mu protects in-memory tokens, pendingStates, and gen. It is NEVER held across HTTP I/O.
//   - refreshMu serializes outbound refresh requests so concurrent callers do not double-rotate
//     single-use refresh tokens, while OAuthStatus() remains completely non-blocking.
//   - gen increments whenever ClearTokens, SaveDirectAccessToken, or ExchangeOAuthCode replaces
//     credentials, preventing a stale in-flight refresh from overwriting newer state.
type oauthTokenStore struct {
	cfg        oauthStoreConfig
	logger     *RingLogger
	httpClient *http.Client

	mu            sync.Mutex
	refreshMu     sync.Mutex
	tokens        carTokenFile
	pendingStates map[string]pendingOAuthSession
	gen           uint64
}

func newOAuthTokenStore(cfg oauthStoreConfig, logger *RingLogger, httpClient *http.Client) *oauthTokenStore {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	return &oauthTokenStore{
		cfg:           cfg,
		logger:        logger,
		httpClient:    httpClient,
		pendingStates: make(map[string]pendingOAuthSession),
	}
}

func (s *oauthTokenStore) loadTokens() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	raw, err := os.ReadFile(s.cfg.TokenFile)
	if err == nil {
		var stored carTokenFile
		if unmarshalErr := json.Unmarshal(raw, &stored); unmarshalErr != nil {
			if s.cfg.HashRefreshSeed {
				if s.logger != nil {
					s.logger.Warnf(s.cfg.LogModule, "Ignoring corrupt %s: %v", s.cfg.TokenFile, unmarshalErr)
				}
			} else {
				return unmarshalErr
			}
		} else {
			s.tokens = stored
		}

		if s.cfg.EnvRefreshToken != "" {
			if s.cfg.HashRefreshSeed {
				sum := sha256.Sum256([]byte(s.cfg.EnvRefreshToken))
				tag := hex.EncodeToString(sum[:8])
				if s.tokens.RefreshToken == "" || s.tokens.SourceRefreshTag != tag {
					s.tokens.RefreshToken = s.cfg.EnvRefreshToken
					s.tokens.SourceRefreshTag = tag
					s.tokens.AccessToken = ""
					s.tokens.ExpiresAt = time.Time{}
				}
			} else if stored.SourceRefreshTag != "" &&
				stored.SourceRefreshTag != s.cfg.EnvRefreshToken &&
				stored.RefreshToken != s.cfg.EnvRefreshToken {
				s.tokens.RefreshToken = s.cfg.EnvRefreshToken
				s.tokens.SourceRefreshTag = s.cfg.EnvRefreshToken
				s.tokens.AccessToken = s.cfg.EnvAccessToken
				s.tokens.ExpiresAt = time.Time{}
			}
		}
		if s.tokens.RefreshToken == "" && s.cfg.EnvRefreshToken != "" {
			s.tokens.RefreshToken = s.cfg.EnvRefreshToken
			s.tokens.SourceRefreshTag = s.refreshSeedTag()
		}
		if s.tokens.RefreshToken == "" && s.cfg.EnvAccessToken != "" {
			s.tokens.AccessToken = s.cfg.EnvAccessToken
			if s.cfg.HashRefreshSeed {
				s.tokens.TokenType = "Bearer"
			} else {
				s.tokens.ExpiresAt = time.Time{}
			}
		}
		if s.tokens.AccessToken == "" && s.cfg.EnvAccessToken != "" {
			s.tokens.AccessToken = s.cfg.EnvAccessToken
		}
		return nil
	}
	if !os.IsNotExist(err) {
		return err
	}

	s.tokens = carTokenFile{
		AccessToken:      s.cfg.EnvAccessToken,
		RefreshToken:     s.cfg.EnvRefreshToken,
		TokenType:        "Bearer",
		SourceRefreshTag: s.refreshSeedTag(),
	}
	return nil
}

func (s *oauthTokenStore) refreshSeedTag() string {
	if s.cfg.EnvRefreshToken == "" {
		return ""
	}
	if s.cfg.HashRefreshSeed {
		sum := sha256.Sum256([]byte(s.cfg.EnvRefreshToken))
		return hex.EncodeToString(sum[:8])
	}
	return s.cfg.EnvRefreshToken
}

func (s *oauthTokenStore) saveTokensLocked() error {
	encoded, err := json.MarshalIndent(s.tokens, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(s.cfg.TokenFile, encoded, 0o600)
}

func (s *oauthTokenStore) canRefreshLocked() bool {
	return s.tokens.RefreshToken != "" && s.cfg.ClientID != "" && s.cfg.ClientSecret != ""
}

func (s *oauthTokenStore) canRefresh() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.canRefreshLocked()
}

func (s *oauthTokenStore) tokenMetadata() (*time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var exp *time.Time
	if !s.tokens.ExpiresAt.IsZero() {
		v := s.tokens.ExpiresAt
		exp = &v
	}
	return exp, s.tokens.RefreshToken != ""
}

func (s *oauthTokenStore) OAuthStatus() CarOAuthStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	var exp *time.Time
	if !s.tokens.ExpiresAt.IsZero() {
		v := s.tokens.ExpiresAt
		exp = &v
	}
	hasClient := s.cfg.ClientID != "" && s.cfg.ClientSecret != ""
	hasRefresh := s.tokens.RefreshToken != ""
	hasAccess := s.tokens.AccessToken != ""
	configured := hasAccess || (hasClient && hasRefresh)
	if s.cfg.IsConfiguredFunc != nil {
		configured = s.cfg.IsConfiguredFunc(hasAccess, hasRefresh, hasClient)
	}
	return CarOAuthStatus{
		Configured:      configured,
		HasClientCreds:  hasClient,
		HasRefreshToken: hasRefresh,
		HasAccessToken:  hasAccess,
		TokenExpiresAt:  exp,
		AuthEndpoint:    s.cfg.AuthEndpoint,
		Scopes:          s.cfg.Scopes,
	}
}

// SaveDirectAccessToken stores a direct/test access token (stripping optional
// "Bearer " prefix). If an OAuth2 refresh token already exists, it is preserved
// so a subsequent 401 can fall back to OAuth2 refresh instead of wiping it.
func (s *oauthTokenStore) SaveDirectAccessToken(rawToken string) error {
	token := strings.TrimSpace(rawToken)
	if strings.HasPrefix(strings.ToLower(token), "bearer ") {
		token = strings.TrimSpace(token[7:])
	}
	if token == "" {
		return errors.New("access token is required")
	}

	now := time.Now().UTC()
	s.mu.Lock()
	s.tokens.AccessToken = token
	s.tokens.TokenType = "Bearer"
	s.tokens.ExpiresAt = time.Time{}
	s.tokens.UpdatedAt = now
	if s.tokens.RefreshToken == "" {
		s.tokens.SourceRefreshTag = "direct-token"
	}
	s.gen++
	err := s.saveTokensLocked()
	s.mu.Unlock()
	if err != nil {
		return fmt.Errorf("persist %s access token: %w", s.cfg.DisplayName, err)
	}

	if s.logger != nil {
		s.logger.Infof(s.cfg.LogModule, "Saved direct %s access token via Web UI; triggering poll", s.cfg.DisplayName)
	}
	if s.cfg.OnTokenSaved != nil {
		s.cfg.OnTokenSaved()
	}
	return nil
}

// ClearTokens removes persisted tokens from disk and clears in-memory state.
func (s *oauthTokenStore) ClearTokens() error {
	s.mu.Lock()
	s.tokens = carTokenFile{}
	s.pendingStates = make(map[string]pendingOAuthSession)
	s.gen++
	s.mu.Unlock()

	if err := os.Remove(s.cfg.TokenFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove %s token file: %w", s.cfg.DisplayName, err)
	}
	if s.logger != nil {
		s.logger.Infof(s.cfg.LogModule, "Cleared stored %s tokens (memory and %s)", s.cfg.DisplayName, s.cfg.TokenFile)
	}
	return nil
}

// BuildOAuthAuthURL generates an authorization URL with PKCE S256 and CSRF state.
func (s *oauthTokenStore) BuildOAuthAuthURL(redirectURI string) (string, string, error) {
	if s.cfg.ClientID == "" || s.cfg.ClientSecret == "" {
		prefix := strings.ToUpper(s.cfg.ProviderID)
		return "", "", fmt.Errorf("%s_CLIENT_ID and %s_CLIENT_SECRET must be configured first", prefix, prefix)
	}
	redirectURI = strings.TrimSpace(redirectURI)
	if redirectURI == "" {
		return "", "", errors.New("redirect_uri is required")
	}

	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return "", "", fmt.Errorf("generate oauth state: %w", err)
	}
	state := hex.EncodeToString(nonce)

	verifierBytes := make([]byte, 32)
	if _, err := rand.Read(verifierBytes); err != nil {
		return "", "", fmt.Errorf("generate PKCE verifier: %w", err)
	}
	codeVerifier := base64.RawURLEncoding.EncodeToString(verifierBytes)
	challengeSum := sha256.Sum256([]byte(codeVerifier))
	codeChallenge := base64.RawURLEncoding.EncodeToString(challengeSum[:])

	now := time.Now().UTC()
	s.mu.Lock()
	for k, entry := range s.pendingStates {
		if now.After(entry.expiresAt) {
			delete(s.pendingStates, k)
		}
	}
	s.pendingStates[state] = pendingOAuthSession{
		expiresAt: now.Add(oauthStateTTL),
		verifier:  codeVerifier,
	}
	s.mu.Unlock()

	q := url.Values{}
	q.Set("client_id", s.cfg.ClientID)
	q.Set("response_type", "code")
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", s.cfg.Scopes)
	q.Set("state", state)
	q.Set("code_challenge", codeChallenge)
	q.Set("code_challenge_method", "S256")

	return s.cfg.AuthEndpoint + "?" + q.Encode(), state, nil
}

// ExchangeOAuthCode exchanges an authorization code (or full callback URL) for
// tokens. Transient errors (network/timeout/429/5xx/redirect_uri mismatch) keep
// the CSRF state alive until its TTL so the user can retry without restarting login.
func (s *oauthTokenStore) ExchangeOAuthCode(ctx context.Context, rawInput, redirectURI, providedState string) error {
	if s.cfg.ClientID == "" || s.cfg.ClientSecret == "" {
		prefix := strings.ToUpper(s.cfg.ProviderID)
		return fmt.Errorf("%s_CLIENT_ID and %s_CLIENT_SECRET must be configured first", prefix, prefix)
	}
	rawInput = strings.TrimSpace(rawInput)
	redirectURI = strings.TrimSpace(redirectURI)
	if rawInput == "" {
		return errors.New("authorization code or callback URL is required")
	}
	if redirectURI == "" {
		return errors.New("redirect_uri is required")
	}

	code := rawInput
	state := strings.TrimSpace(providedState)
	if strings.Contains(rawInput, "://") || strings.Contains(rawInput, "code=") || strings.Contains(rawInput, "error=") {
		parseTarget := rawInput
		if strings.HasPrefix(parseTarget, "?") {
			parseTarget = "http://localhost" + parseTarget
		}
		if parsed, err := url.Parse(parseTarget); err == nil {
			q := parsed.Query()
			if errParam := strings.TrimSpace(q.Get("error")); errParam != "" {
				desc := strings.TrimSpace(q.Get("error_description"))
				if desc != "" {
					return fmt.Errorf("%s login error: %s (%s)", s.cfg.ProviderID, errParam, desc)
				}
				return fmt.Errorf("%s login error: %s", s.cfg.ProviderID, errParam)
			}
			if c := strings.TrimSpace(q.Get("code")); c != "" {
				code = c
			}
			if st := strings.TrimSpace(q.Get("state")); st != "" {
				state = st
			}
		}
	}

	if state == "" {
		return errors.New("missing OAuth2 state; generate a fresh login link and paste the full callback URL")
	}

	now := time.Now().UTC()
	s.mu.Lock()
	entry, ok := s.pendingStates[state]
	if ok && now.After(entry.expiresAt) {
		delete(s.pendingStates, state)
		ok = false
	}
	s.mu.Unlock()
	if !ok {
		return errors.New("invalid or expired OAuth2 state; generate a fresh login link and try again")
	}
	codeVerifier := entry.verifier

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	if !s.cfg.UseBasicAuth {
		form.Set("client_id", s.cfg.ClientID)
		form.Set("client_secret", s.cfg.ClientSecret)
	}
	if s.cfg.Audience != "" {
		form.Set("audience", s.cfg.Audience)
	}
	if codeVerifier != "" {
		form.Set("code_verifier", codeVerifier)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("build %s token exchange request: %w", s.cfg.DisplayName, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if s.cfg.UseBasicAuth {
		req.SetBasicAuth(s.cfg.ClientID, s.cfg.ClientSecret)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("%s token exchange request failed: %w", s.cfg.DisplayName, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read %s token exchange response: %w", s.cfg.DisplayName, err)
	}

	var tokenResp carOAuthResponse
	_ = json.Unmarshal(body, &tokenResp)
	if resp.StatusCode != http.StatusOK {
		// Only consume the CSRF state if the authorization code itself is dead.
		if (resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized) &&
			strings.EqualFold(tokenResp.Error, "invalid_grant") {
			s.mu.Lock()
			delete(s.pendingStates, state)
			s.mu.Unlock()
		}
		detail := strings.TrimSpace(string(body))
		if tokenResp.Error != "" {
			detail = tokenResp.Error
			if tokenResp.ErrorDescription != "" {
				detail += ": " + tokenResp.ErrorDescription
			}
		}
		return &apiHTTPStatusError{
			StatusCode: resp.StatusCode,
			RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After")),
			Message:    fmt.Sprintf("%s token exchange HTTP %d: %s", s.cfg.DisplayName, resp.StatusCode, detail),
		}
	}
	if tokenResp.AccessToken == "" {
		return fmt.Errorf("%s token exchange response missing access_token", s.cfg.DisplayName)
	}

	now = time.Now().UTC()
	s.mu.Lock()
	delete(s.pendingStates, state)
	s.tokens.AccessToken = tokenResp.AccessToken
	if tokenResp.RefreshToken != "" {
		s.tokens.RefreshToken = tokenResp.RefreshToken
	}
	if tokenResp.TokenType != "" {
		s.tokens.TokenType = tokenResp.TokenType
	} else {
		s.tokens.TokenType = "Bearer"
	}
	if tokenResp.ExpiresIn > 0 {
		s.tokens.ExpiresAt = now.Add(time.Duration(tokenResp.ExpiresIn) * time.Second)
	} else {
		s.tokens.ExpiresAt = now.Add(5 * time.Minute)
	}
	s.tokens.UpdatedAt = now
	s.tokens.SourceRefreshTag = "oauth-ui"
	s.gen++
	err = s.saveTokensLocked()
	s.mu.Unlock()
	if err != nil {
		return fmt.Errorf("persist %s OAuth2 token: %w", s.cfg.DisplayName, err)
	}

	if s.logger != nil {
		s.logger.Infof(s.cfg.LogModule, "Connected %s account via OAuth2 setup helper (expires in %ds)", s.cfg.DisplayName, tokenResp.ExpiresIn)
	}
	if s.cfg.OnTokenSaved != nil {
		s.cfg.OnTokenSaved()
	}
	return nil
}

// ensureAccessToken returns a valid access token without holding s.mu during
// outbound HTTP refresh calls, while refreshMu prevents concurrent double-rotation.
func (s *oauthTokenStore) ensureAccessToken(ctx context.Context, forceRefresh bool) (string, error) {
	now := time.Now().UTC()
	s.mu.Lock()
	hasValidAccess := s.tokens.AccessToken != "" &&
		(s.tokens.ExpiresAt.IsZero() || now.Add(60*time.Second).Before(s.tokens.ExpiresAt))
	if !forceRefresh && hasValidAccess {
		tok := s.tokens.AccessToken
		s.mu.Unlock()
		return tok, nil
	}
	if !s.canRefreshLocked() {
		if !forceRefresh && s.tokens.AccessToken != "" {
			tok := s.tokens.AccessToken
			s.mu.Unlock()
			return tok, nil
		}
		s.mu.Unlock()
		return "", fmt.Errorf("no valid %s access token and refresh credentials unavailable", s.cfg.DisplayName)
	}
	s.mu.Unlock()

	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()

	now = time.Now().UTC()
	s.mu.Lock()
	hasValidAccess = s.tokens.AccessToken != "" &&
		(s.tokens.ExpiresAt.IsZero() || now.Add(60*time.Second).Before(s.tokens.ExpiresAt))
	if !forceRefresh && hasValidAccess {
		tok := s.tokens.AccessToken
		s.mu.Unlock()
		return tok, nil
	}
	if !s.canRefreshLocked() {
		if !forceRefresh && s.tokens.AccessToken != "" {
			tok := s.tokens.AccessToken
			s.mu.Unlock()
			return tok, nil
		}
		s.mu.Unlock()
		return "", fmt.Errorf("no valid %s access token and refresh credentials unavailable", s.cfg.DisplayName)
	}
	refreshToken := s.tokens.RefreshToken
	startGen := s.gen
	s.mu.Unlock()

	tokenResp, err := s.doRefreshHTTP(ctx, refreshToken)
	if err != nil {
		return "", err
	}

	now = time.Now().UTC()
	s.mu.Lock()
	if s.gen != startGen {
		// Tokens were cleared or replaced while refresh was in flight; do not clobber.
		tok := s.tokens.AccessToken
		s.mu.Unlock()
		if tok == "" {
			return "", fmt.Errorf("%s credentials were modified during token refresh", s.cfg.DisplayName)
		}
		return tok, nil
	}
	s.tokens.AccessToken = tokenResp.AccessToken
	if tokenResp.RefreshToken != "" {
		s.tokens.RefreshToken = tokenResp.RefreshToken
	}
	if tokenResp.TokenType != "" {
		s.tokens.TokenType = tokenResp.TokenType
	} else if s.tokens.TokenType == "" {
		s.tokens.TokenType = "Bearer"
	}
	if tokenResp.ExpiresIn > 0 {
		s.tokens.ExpiresAt = now.Add(time.Duration(tokenResp.ExpiresIn) * time.Second)
	} else {
		s.tokens.ExpiresAt = now.Add(5 * time.Minute)
	}
	s.tokens.UpdatedAt = now
	if s.tokens.SourceRefreshTag == "" {
		s.tokens.SourceRefreshTag = s.refreshSeedTag()
	}
	saveErr := s.saveTokensLocked()
	tok := s.tokens.AccessToken
	s.mu.Unlock()

	if saveErr != nil {
		if s.logger != nil {
			s.logger.Warnf(s.cfg.LogModule, "Token refreshed but failed to persist to %s: %v", s.cfg.TokenFile, saveErr)
		}
	} else if s.logger != nil {
		s.logger.Infof(s.cfg.LogModule, "Refreshed and persisted rotated %s OAuth2 token (expires in %ds)", s.cfg.DisplayName, tokenResp.ExpiresIn)
	}
	return tok, nil
}

func (s *oauthTokenStore) doRefreshHTTP(ctx context.Context, refreshToken string) (carOAuthResponse, error) {
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", refreshToken)
	if !s.cfg.UseBasicAuth {
		form.Set("client_id", s.cfg.ClientID)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return carOAuthResponse{}, fmt.Errorf("build %s token refresh request: %w", s.cfg.DisplayName, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if s.cfg.UseBasicAuth {
		req.SetBasicAuth(s.cfg.ClientID, s.cfg.ClientSecret)
	}

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return carOAuthResponse{}, fmt.Errorf("%s token refresh request failed: %w", s.cfg.DisplayName, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return carOAuthResponse{}, fmt.Errorf("read %s token refresh response: %w", s.cfg.DisplayName, err)
	}

	var tokenResp carOAuthResponse
	_ = json.Unmarshal(body, &tokenResp)
	if resp.StatusCode != http.StatusOK {
		detail := strings.TrimSpace(string(body))
		if tokenResp.Error != "" {
			detail = tokenResp.Error
			if tokenResp.ErrorDescription != "" {
				detail += ": " + tokenResp.ErrorDescription
			}
		}
		return carOAuthResponse{}, &apiHTTPStatusError{
			StatusCode: resp.StatusCode,
			RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After")),
			Message:    fmt.Sprintf("%s token refresh HTTP %d: %s", s.cfg.DisplayName, resp.StatusCode, detail),
		}
	}
	if tokenResp.AccessToken == "" {
		return carOAuthResponse{}, fmt.Errorf("%s token refresh response missing access_token", s.cfg.DisplayName)
	}
	return tokenResp, nil
}

// runAdaptiveCarPoller runs the shared adaptive polling loop with exponential
// error backoff and Retry-After support for any CarProvider.
func runAdaptiveCarPoller(
	ctx context.Context,
	provider CarProvider,
	logger *RingLogger,
	wakeCh <-chan struct{},
	baseActiveInterval time.Duration,
	adaptiveFn func(CarState, bool) (time.Duration, string),
	isHomeActive func() bool,
	onUpdate func(CarState),
) {
	mod := provider.ProviderID()
	name := provider.DisplayName()
	var lastGoodState CarState
	lastMode := ""
	consecutiveErrors := 0

	poll := func() time.Duration {
		if !provider.OAuthStatus().Configured {
			return 30 * time.Second
		}

		pollCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()

		st, err := provider.PollOnce(pollCtx)
		if err != nil {
			consecutiveErrors++
			var retryAfter time.Duration
			var httpErr *apiHTTPStatusError
			if errors.As(err, &httpErr) {
				retryAfter = httpErr.RetryAfter
			}
			nextInterval := computeBackoffInterval(baseActiveInterval, consecutiveErrors, retryAfter, defaultMaxErrorBackoff)
			st.PollMode = "backoff"
			if logger != nil {
				logger.Warnf(mod, "Poll failed (attempt %d, next retry in %s): %v", consecutiveErrors, nextInterval, err)
			}
			if lastMode != st.PollMode && lastMode != "" && logger != nil {
				logger.Infof(mod, "Adaptive polling switched %s -> %s (next poll in %s)", lastMode, st.PollMode, nextInterval)
			}
			lastMode = st.PollMode
			if onUpdate != nil {
				onUpdate(st)
			}
			return nextInterval
		}

		consecutiveErrors = 0
		lastGoodState = st
		homeActive := isHomeActive != nil && isHomeActive()
		nextInterval, mode := adaptiveFn(lastGoodState, homeActive)
		st.PollMode = mode

		if logger != nil {
			socText := "N/A"
			if st.BatteryChargeLevel != nil {
				socText = fmt.Sprintf("%.1f%%", *st.BatteryChargeLevel)
			}
			powerText := "N/A"
			if st.ChargingPowerW != nil {
				powerText = fmt.Sprintf("%.0fW", *st.ChargingPowerW)
			}
			targetText := "N/A"
			if st.TargetSocPercent != nil {
				targetText = fmt.Sprintf("%d%%", *st.TargetSocPercent)
			}
			etaText := "N/A"
			if st.EstimatedChargeMinutes != nil {
				etaText = fmt.Sprintf("%dm", *st.EstimatedChargeMinutes)
			}
			logger.Debugf(mod, "Poll OK (%s/%s): conn=%s charging=%s power=%s soc=%s target=%s eta=%s",
				mode, nextInterval, st.ChargerConnectionStatus, st.ChargingStatus, powerText, socText, targetText, etaText)
		}

		if mode != lastMode && lastMode != "" && logger != nil {
			logger.Infof(mod, "Adaptive polling switched %s -> %s (next poll in %s)", lastMode, mode, nextInterval)
		}
		lastMode = mode
		if onUpdate != nil {
			onUpdate(st)
		}
		return nextInterval
	}

	nextDelay := poll()
	timer := time.NewTimer(nextDelay)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			if logger != nil {
				logger.Infof(mod, "%s poller stopped", name)
			}
			return
		case <-wakeCh:
			consecutiveErrors = 0
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(poll())
		case <-timer.C:
			timer.Reset(poll())
		}
	}
}
