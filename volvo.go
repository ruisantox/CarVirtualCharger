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
	"math"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	defaultVolvoIdlePollInterval = 15 * time.Minute
	defaultVolvoOAuthScopes      = "openid energy:state:read energy:capability:read"
	oauthStateTTL                = 15 * time.Minute
)

type VolvoState struct {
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
	Latitude                *float64   `json:"latitude,omitempty"`
	Longitude               *float64   `json:"longitude,omitempty"`
	LocationUpdatedAt       *time.Time `json:"location_updated_at,omitempty"`
	TokenExpiresAt          *time.Time `json:"token_expires_at,omitempty"`
	HasRefreshToken         bool       `json:"has_refresh_token"`
	PollMode                string     `json:"poll_mode,omitempty"`
	LastPollAt              *time.Time `json:"last_poll_at"`
	LastSuccessAt           *time.Time `json:"last_success_at"`
	LastError               string     `json:"last_error"`
}

type VolvoOAuthStatus struct {
	Configured      bool       `json:"configured"`
	HasClientCreds  bool       `json:"has_client_creds"`
	HasRefreshToken bool       `json:"has_refresh_token"`
	HasAccessToken  bool       `json:"has_access_token"`
	TokenExpiresAt  *time.Time `json:"token_expires_at,omitempty"`
	AuthEndpoint    string     `json:"auth_endpoint"`
	Scopes          string     `json:"scopes"`
}

// CarController abstracts charging actuation for the configured vehicle/wallbox.
type CarController interface {
	ApplyChargeLimit(ctx context.Context, limitW *float64, limitA *float64, active bool) (string, error)
}

// VolvoReadOnlyController documents that Volvo Energy API v2 is strictly
// read-only (no vehicle-side remote start/stop or current limit commands).
type VolvoReadOnlyController struct{}

func (VolvoReadOnlyController) ApplyChargeLimit(_ context.Context, limitW *float64, limitA *float64, active bool) (string, error) {
	if !active {
		return "Victron limit cleared (Volvo Energy API v2 is read-only; no remote command sent)", nil
	}
	switch {
	case limitW != nil && limitA != nil:
		return fmt.Sprintf("Victron requested %.0f W / %.1f A (Volvo Energy API v2 is read-only — pair a controllable wallbox to actuate)", *limitW, *limitA), nil
	case limitW != nil:
		return fmt.Sprintf("Victron requested %.0f W (Volvo Energy API v2 is read-only — pair a controllable wallbox to actuate)", *limitW), nil
	case limitA != nil:
		return fmt.Sprintf("Victron requested %.1f A (Volvo Energy API v2 is read-only — pair a controllable wallbox to actuate)", *limitA), nil
	default:
		return "Victron sent load control update (Volvo Energy API v2 is read-only)", nil
	}
}

type volvoTokenFile struct {
	AccessToken      string    `json:"access_token"`
	RefreshToken     string    `json:"refresh_token"`
	TokenType        string    `json:"token_type"`
	ExpiresAt        time.Time `json:"expires_at"`
	UpdatedAt        time.Time `json:"updated_at"`
	SourceRefreshTag string    `json:"source_refresh_tag,omitempty"`
}

type volvoOAuthResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	TokenType        string `json:"token_type"`
	ExpiresIn        int64  `json:"expires_in"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

type volvoEnergyStateResponse struct {
	BatteryChargeLevel      *volvoFloatResource  `json:"batteryChargeLevel"`
	ElectricRange           *volvoFloatResource  `json:"electricRange"`
	ChargerConnectionStatus *volvoStringResource `json:"chargerConnectionStatus"`
	ChargingStatus          *volvoStringResource `json:"chargingStatus"`
	ChargingSystemStatus    *volvoStringResource `json:"chargingSystemStatus"`
	ChargerPowerStatus      *volvoStringResource `json:"chargerPowerStatus"`
	ChargingType            *volvoStringResource `json:"chargingType"`
	ChargingPower           *volvoFloatResource  `json:"chargingPower"`
	TargetBatteryLevel      *volvoFloatResource  `json:"targetBatteryChargeLevel"`
	EstimatedChargingTime   *volvoFloatResource  `json:"estimatedChargingTimeToTargetBatteryChargeLevel"`
	ChargingCurrentLimit    *volvoFloatResource  `json:"chargingCurrentLimit"`
}

type volvoFloatResource struct {
	Status    string   `json:"status"`
	Value     *float64 `json:"value"`
	Unit      string   `json:"unit"`
	UpdatedAt string   `json:"updatedAt"`
	Code      string   `json:"code"`
	Message   string   `json:"message"`
}

type volvoIntResource struct {
	Status    string `json:"status"`
	Value     *int   `json:"value"`
	Unit      string `json:"unit"`
	UpdatedAt string `json:"updatedAt"`
	Code      string `json:"code"`
	Message   string `json:"message"`
}

type volvoStringResource struct {
	Status    string  `json:"status"`
	Value     *string `json:"value"`
	UpdatedAt string  `json:"updatedAt"`
	Code      string  `json:"code"`
	Message   string  `json:"message"`
}

type pendingOAuthSession struct {
	expiresAt time.Time
	verifier  string
}

type VolvoPoller struct {
	cfg        Config
	logger     *RingLogger
	httpClient *http.Client

	mu            sync.Mutex
	tokens        volvoTokenFile
	pendingStates map[string]pendingOAuthSession
	wakeCh        chan struct{}
}

func NewVolvoPoller(cfg Config, logger *RingLogger, client *http.Client) (*VolvoPoller, error) {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}

	p := &VolvoPoller{
		cfg:           cfg,
		logger:        logger,
		httpClient:    client,
		pendingStates: make(map[string]pendingOAuthSession),
		wakeCh:        make(chan struct{}, 1),
	}

	if err := p.loadTokens(); err != nil {
		logger.Warnf("volvo", "Could not load %s: %v", cfg.VolvoTokenFile(), err)
	}

	return p, nil
}

// TriggerPoll wakes the Run loop to perform an immediate poll (non-blocking).
func (p *VolvoPoller) TriggerPoll() {
	if p == nil || p.wakeCh == nil {
		return
	}
	select {
	case p.wakeCh <- struct{}{}:
	default:
	}
}

func (p *VolvoPoller) authEndpointURL() string {
	tokenURL := strings.TrimSpace(p.cfg.VolvoTokenURL)
	if strings.HasSuffix(tokenURL, "/token") {
		return strings.TrimSuffix(tokenURL, "/token") + "/auth"
	}
	return "https://auth.volvocars.com/realms/volvocars/protocol/openid-connect/auth"
}

func (p *VolvoPoller) OAuthStatus() VolvoOAuthStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	var exp *time.Time
	if !p.tokens.ExpiresAt.IsZero() {
		v := p.tokens.ExpiresAt
		exp = &v
	}
	hasClient := p.cfg.VolvoClientID != "" && p.cfg.VolvoClientSecret != ""
	hasRefresh := p.tokens.RefreshToken != ""
	hasAccess := p.tokens.AccessToken != ""
	return VolvoOAuthStatus{
		Configured:      (hasAccess || (hasClient && hasRefresh)) && p.cfg.VolvoVIN != "" && p.cfg.VolvoAPIKey != "",
		HasClientCreds:  hasClient,
		HasRefreshToken: hasRefresh,
		HasAccessToken:  hasAccess,
		TokenExpiresAt:  exp,
		AuthEndpoint:    p.authEndpointURL(),
		Scopes:          defaultVolvoOAuthScopes,
	}
}

// SaveDirectAccessToken stores a direct/test Volvo access token (stripping any
// optional "Bearer " prefix) to volvo_token.json and triggers an immediate poll.
func (p *VolvoPoller) SaveDirectAccessToken(rawToken string) error {
	token := strings.TrimSpace(rawToken)
	if strings.HasPrefix(strings.ToLower(token), "bearer ") {
		token = strings.TrimSpace(token[7:])
	}
	if token == "" {
		return errors.New("access token is required")
	}

	now := time.Now().UTC()
	p.mu.Lock()
	p.tokens.AccessToken = token
	p.tokens.RefreshToken = ""
	p.tokens.TokenType = "Bearer"
	p.tokens.ExpiresAt = time.Time{}
	p.tokens.UpdatedAt = now
	p.tokens.SourceRefreshTag = "direct-token"
	err := p.saveTokensLocked()
	p.mu.Unlock()
	if err != nil {
		return fmt.Errorf("persist Volvo access token: %w", err)
	}

	p.logger.Infof("volvo", "Saved direct Volvo access token via Web UI; triggering poll")
	p.TriggerPoll()
	return nil
}

// ClearTokens removes persisted volvo_token.json and clears in-memory OAuth2/access tokens.
func (p *VolvoPoller) ClearTokens() error {
	p.mu.Lock()
	p.tokens = volvoTokenFile{}
	p.pendingStates = make(map[string]pendingOAuthSession)
	p.mu.Unlock()

	if err := os.Remove(p.cfg.VolvoTokenFile()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove Volvo token file: %w", err)
	}
	p.logger.Infof("volvo", "Cleared stored Volvo tokens (memory and volvo_token.json)")
	return nil
}

// BuildOAuthAuthURL generates the Volvo Keycloak authorization URL and stores a
// short-lived CSRF state nonce.
func (p *VolvoPoller) BuildOAuthAuthURL(redirectURI string) (string, string, error) {
	if p.cfg.VolvoClientID == "" || p.cfg.VolvoClientSecret == "" {
		return "", "", errors.New("VOLVO_CLIENT_ID and VOLVO_CLIENT_SECRET must be configured first")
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

	// Generate PKCE S256 verifier/challenge (required by newer Volvo Keycloak vid-dc-* apps)
	verifierBytes := make([]byte, 32)
	if _, err := rand.Read(verifierBytes); err != nil {
		return "", "", fmt.Errorf("generate PKCE verifier: %w", err)
	}
	codeVerifier := base64.RawURLEncoding.EncodeToString(verifierBytes)
	challengeSum := sha256.Sum256([]byte(codeVerifier))
	codeChallenge := base64.RawURLEncoding.EncodeToString(challengeSum[:])

	now := time.Now().UTC()
	p.mu.Lock()
	for k, entry := range p.pendingStates {
		if now.After(entry.expiresAt) {
			delete(p.pendingStates, k)
		}
	}
	p.pendingStates[state] = pendingOAuthSession{
		expiresAt: now.Add(oauthStateTTL),
		verifier:  codeVerifier,
	}
	p.mu.Unlock()

	q := url.Values{}
	q.Set("client_id", p.cfg.VolvoClientID)
	q.Set("response_type", "code")
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", p.oauthScopes())
	q.Set("state", state)
	q.Set("code_challenge", codeChallenge)
	q.Set("code_challenge_method", "S256")

	return p.authEndpointURL() + "?" + q.Encode(), state, nil
}

// ExchangeOAuthCode accepts either a raw authorization code or a full pasted
// callback URL, exchanges it for OAuth2 tokens, and persists volvo_token.json.
func (p *VolvoPoller) ExchangeOAuthCode(ctx context.Context, rawInput, redirectURI, providedState string) error {
	if p.cfg.VolvoClientID == "" || p.cfg.VolvoClientSecret == "" {
		return errors.New("VOLVO_CLIENT_ID and VOLVO_CLIENT_SECRET must be configured first")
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
	if strings.Contains(rawInput, "code=") {
		parseTarget := rawInput
		if strings.HasPrefix(parseTarget, "?") {
			parseTarget = "http://localhost" + parseTarget
		}
		if parsed, err := url.Parse(parseTarget); err == nil {
			q := parsed.Query()
			if c := strings.TrimSpace(q.Get("code")); c != "" {
				code = c
			}
			if s := strings.TrimSpace(q.Get("state")); s != "" {
				state = s
			}
			if errParam := strings.TrimSpace(q.Get("error")); errParam != "" {
				desc := strings.TrimSpace(q.Get("error_description"))
				if desc != "" {
					return fmt.Errorf("volvo login error: %s (%s)", errParam, desc)
				}
				return fmt.Errorf("volvo login error: %s", errParam)
			}
		}
	}

	// Strictly validate CSRF state and recover PKCE verifier
	if state == "" {
		return errors.New("missing OAuth2 state; generate a fresh login link and paste the full callback URL")
	}
	now := time.Now().UTC()
	p.mu.Lock()
	entry, ok := p.pendingStates[state]
	if ok {
		delete(p.pendingStates, state)
	}
	p.mu.Unlock()
	if !ok || now.After(entry.expiresAt) {
		return errors.New("invalid or expired OAuth2 state; generate a fresh login link and try again")
	}
	codeVerifier := entry.verifier

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	if codeVerifier != "" {
		form.Set("code_verifier", codeVerifier)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.VolvoTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("build token exchange request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.SetBasicAuth(p.cfg.VolvoClientID, p.cfg.VolvoClientSecret)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("token exchange request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read token exchange response: %w", err)
	}

	var tokenResp volvoOAuthResponse
	_ = json.Unmarshal(body, &tokenResp)
	if resp.StatusCode != http.StatusOK {
		detail := strings.TrimSpace(string(body))
		if tokenResp.Error != "" {
			detail = tokenResp.Error
			if tokenResp.ErrorDescription != "" {
				detail += ": " + tokenResp.ErrorDescription
			}
		}
		return fmt.Errorf("token exchange HTTP %d: %s", resp.StatusCode, detail)
	}
	if tokenResp.AccessToken == "" {
		return errors.New("token exchange response missing access_token")
	}

	now = time.Now().UTC()
	p.mu.Lock()
	p.tokens.AccessToken = tokenResp.AccessToken
	if tokenResp.RefreshToken != "" {
		p.tokens.RefreshToken = tokenResp.RefreshToken
	}
	if tokenResp.TokenType != "" {
		p.tokens.TokenType = tokenResp.TokenType
	} else {
		p.tokens.TokenType = "Bearer"
	}
	if tokenResp.ExpiresIn > 0 {
		p.tokens.ExpiresAt = now.Add(time.Duration(tokenResp.ExpiresIn) * time.Second)
	} else {
		p.tokens.ExpiresAt = now.Add(5 * time.Minute)
	}
	p.tokens.UpdatedAt = now
	p.tokens.SourceRefreshTag = "oauth-ui"
	err = p.saveTokensLocked()
	p.mu.Unlock()
	if err != nil {
		return fmt.Errorf("persist Volvo OAuth2 token: %w", err)
	}

	p.logger.Infof("volvo", "Connected Volvo account via OAuth2 setup helper (expires in %ds)", tokenResp.ExpiresIn)
	p.TriggerPoll()
	return nil
}

func (p *VolvoPoller) loadTokens() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	raw, err := os.ReadFile(p.cfg.VolvoTokenFile())
	if err == nil {
		var stored volvoTokenFile
		if unmarshalErr := json.Unmarshal(raw, &stored); unmarshalErr != nil {
			return unmarshalErr
		}
		p.tokens = stored
		// If the user provided a brand new VOLVO_REFRESH_TOKEN via env that differs from
		// the tag that originally seeded volvo_token.json, adopt the new seed.
		if p.cfg.VolvoRefreshToken != "" &&
			stored.SourceRefreshTag != "" &&
			stored.SourceRefreshTag != p.cfg.VolvoRefreshToken &&
			stored.RefreshToken != p.cfg.VolvoRefreshToken {
			p.tokens.RefreshToken = p.cfg.VolvoRefreshToken
			p.tokens.SourceRefreshTag = p.cfg.VolvoRefreshToken
			p.tokens.AccessToken = p.cfg.VolvoAccessToken
			p.tokens.ExpiresAt = time.Time{}
		}
		if p.tokens.RefreshToken == "" && p.cfg.VolvoRefreshToken != "" {
			p.tokens.RefreshToken = p.cfg.VolvoRefreshToken
			p.tokens.SourceRefreshTag = p.cfg.VolvoRefreshToken
		}
		if p.tokens.RefreshToken == "" && p.cfg.VolvoAccessToken != "" {
			p.tokens.AccessToken = p.cfg.VolvoAccessToken
			p.tokens.ExpiresAt = time.Time{}
		}
		if p.tokens.AccessToken == "" && p.cfg.VolvoAccessToken != "" {
			p.tokens.AccessToken = p.cfg.VolvoAccessToken
		}
		return nil
	}
	if !os.IsNotExist(err) {
		return err
	}

	p.tokens = volvoTokenFile{
		AccessToken:      p.cfg.VolvoAccessToken,
		RefreshToken:     p.cfg.VolvoRefreshToken,
		TokenType:        "Bearer",
		SourceRefreshTag: p.cfg.VolvoRefreshToken,
	}
	return nil
}

func (p *VolvoPoller) saveTokensLocked() error {
	encoded, err := json.MarshalIndent(p.tokens, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(p.cfg.VolvoTokenFile(), encoded, 0o600)
}

func (p *VolvoPoller) canRefreshLocked() bool {
	return p.tokens.RefreshToken != "" && p.cfg.VolvoClientID != "" && p.cfg.VolvoClientSecret != ""
}

func (p *VolvoPoller) ensureAccessToken(ctx context.Context, forceRefresh bool) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	now := time.Now().UTC()
	hasValidAccess := p.tokens.AccessToken != "" &&
		(p.tokens.ExpiresAt.IsZero() || now.Add(60*time.Second).Before(p.tokens.ExpiresAt))

	if !forceRefresh && hasValidAccess {
		return p.tokens.AccessToken, nil
	}

	if !p.canRefreshLocked() {
		if !forceRefresh && p.tokens.AccessToken != "" {
			return p.tokens.AccessToken, nil
		}
		return "", errors.New("no valid access token and refresh credentials unavailable")
	}

	if err := p.refreshTokenLocked(ctx); err != nil {
		return "", err
	}
	return p.tokens.AccessToken, nil
}

func (p *VolvoPoller) refreshTokenLocked(ctx context.Context) error {
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("refresh_token", p.tokens.RefreshToken)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.VolvoTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("build token refresh request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	req.SetBasicAuth(p.cfg.VolvoClientID, p.cfg.VolvoClientSecret)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("token refresh request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read token refresh response: %w", err)
	}

	var tokenResp volvoOAuthResponse
	_ = json.Unmarshal(body, &tokenResp)

	if resp.StatusCode != http.StatusOK {
		detail := strings.TrimSpace(string(body))
		if tokenResp.Error != "" {
			detail = tokenResp.Error
			if tokenResp.ErrorDescription != "" {
				detail += ": " + tokenResp.ErrorDescription
			}
		}
		return fmt.Errorf("token refresh HTTP %d: %s", resp.StatusCode, detail)
	}

	if tokenResp.AccessToken == "" {
		return errors.New("token refresh response missing access_token")
	}

	now := time.Now().UTC()
	p.tokens.AccessToken = tokenResp.AccessToken
	if tokenResp.RefreshToken != "" {
		p.tokens.RefreshToken = tokenResp.RefreshToken
	}
	if tokenResp.TokenType != "" {
		p.tokens.TokenType = tokenResp.TokenType
	} else if p.tokens.TokenType == "" {
		p.tokens.TokenType = "Bearer"
	}
	if tokenResp.ExpiresIn > 0 {
		p.tokens.ExpiresAt = now.Add(time.Duration(tokenResp.ExpiresIn) * time.Second)
	} else {
		p.tokens.ExpiresAt = now.Add(5 * time.Minute)
	}
	p.tokens.UpdatedAt = now
	if p.tokens.SourceRefreshTag == "" {
		p.tokens.SourceRefreshTag = p.cfg.VolvoRefreshToken
	}

	if err := p.saveTokensLocked(); err != nil {
		p.logger.Warnf("volvo", "Token refreshed but failed to persist to %s: %v", p.cfg.VolvoTokenFile(), err)
	} else {
		p.logger.Infof("volvo", "Refreshed and persisted rotated Volvo OAuth2 token (expires in %ds)", tokenResp.ExpiresIn)
	}

	return nil
}

func (p *VolvoPoller) fetchEnergyState(ctx context.Context, accessToken string) (*http.Response, []byte, error) {
	endpoint := fmt.Sprintf("%s/vehicles/%s/state", p.cfg.VolvoAPIBaseURL, url.PathEscape(p.cfg.VolvoVIN))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("vcc-api-key", p.cfg.VolvoAPIKey)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return resp, nil, err
	}
	return resp, body, nil
}

func (p *VolvoPoller) PollOnce(ctx context.Context) (VolvoState, error) {
	now := time.Now().UTC()
	state := VolvoState{
		LastPollAt: &now,
	}

	token, err := p.ensureAccessToken(ctx, false)
	if err != nil {
		state.LastError = err.Error()
		return state, err
	}

	resp, body, err := p.fetchEnergyState(ctx, token)
	if err != nil {
		state.LastError = err.Error()
		return state, err
	}

	if resp.StatusCode == http.StatusUnauthorized {
		p.mu.Lock()
		canRefresh := p.canRefreshLocked()
		p.mu.Unlock()
		if !canRefresh {
			errMsg := "Volvo access token expired or invalid (401) — paste a fresh Test Access Token in Car Account Setup or connect via OAuth2"
			state.LastError = errMsg
			return state, errors.New(errMsg)
		}
		p.logger.Warnf("volvo", "Energy API returned 401; attempting OAuth2 token refresh")
		refreshedToken, refreshErr := p.ensureAccessToken(ctx, true)
		if refreshErr != nil {
			state.LastError = refreshErr.Error()
			return state, refreshErr
		}
		resp, body, err = p.fetchEnergyState(ctx, refreshedToken)
		if err != nil {
			state.LastError = err.Error()
			return state, err
		}
	}

	if resp.StatusCode != http.StatusOK {
		errMsg := fmt.Sprintf("Volvo Energy API HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		state.LastError = errMsg
		return state, errors.New(errMsg)
	}

	var parsed volvoEnergyStateResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		errMsg := fmt.Sprintf("decode Volvo Energy API response: %v", err)
		state.LastError = errMsg
		return state, errors.New(errMsg)
	}

	successAt := time.Now().UTC()
	state.Available = true
	state.LastSuccessAt = &successAt

	if r := parsed.ChargerConnectionStatus; r != nil && (r.Status == "" || strings.EqualFold(r.Status, "OK")) && r.Value != nil {
		state.ChargerConnectionStatus = strings.ToUpper(strings.TrimSpace(*r.Value))
	}
	if r := parsed.ChargingStatus; r != nil && (r.Status == "" || strings.EqualFold(r.Status, "OK")) && r.Value != nil {
		state.ChargingStatus = strings.ToUpper(strings.TrimSpace(*r.Value))
	}
	if state.ChargingStatus == "" {
		if r := parsed.ChargingSystemStatus; r != nil && (r.Status == "" || strings.EqualFold(r.Status, "OK")) && r.Value != nil {
			state.ChargingStatus = strings.ToUpper(strings.TrimSpace(*r.Value))
		}
	}
	if state.ChargingStatus == "" {
		if r := parsed.ChargerPowerStatus; r != nil && (r.Status == "" || strings.EqualFold(r.Status, "OK")) && r.Value != nil {
			state.ChargingStatus = strings.ToUpper(strings.TrimSpace(*r.Value))
		}
	}
	if r := parsed.ChargingType; r != nil && (r.Status == "" || strings.EqualFold(r.Status, "OK")) && r.Value != nil {
		state.ChargingType = strings.ToUpper(strings.TrimSpace(*r.Value))
	}
	if r := parsed.BatteryChargeLevel; r != nil && (r.Status == "" || strings.EqualFold(r.Status, "OK")) && r.Value != nil {
		val := *r.Value
		state.BatteryChargeLevel = &val
	}
	if r := parsed.ElectricRange; r != nil && (r.Status == "" || strings.EqualFold(r.Status, "OK")) && r.Value != nil {
		val := int(math.Round(*r.Value))
		state.ElectricRangeKm = &val
	}
	if r := parsed.ChargingPower; r != nil && (r.Status == "" || strings.EqualFold(r.Status, "OK")) && r.Value != nil {
		val := *r.Value
		state.ChargingPowerW = &val
	}
	if r := parsed.TargetBatteryLevel; r != nil && (r.Status == "" || strings.EqualFold(r.Status, "OK")) && r.Value != nil {
		val := int(math.Round(*r.Value))
		state.TargetSocPercent = &val
	}
	if r := parsed.EstimatedChargingTime; r != nil && (r.Status == "" || strings.EqualFold(r.Status, "OK")) && r.Value != nil {
		val := int(math.Round(*r.Value))
		state.EstimatedChargeMinutes = &val
	}
	if r := parsed.ChargingCurrentLimit; r != nil && (r.Status == "" || strings.EqualFold(r.Status, "OK")) && r.Value != nil {
		val := int(math.Round(*r.Value))
		state.ChargingCurrentLimitA = &val
	}
	p.logger.Debugf("volvo", "Raw energy state: %s", strings.TrimSpace(string(body)))

	p.mu.Lock()
	if !p.tokens.ExpiresAt.IsZero() {
		exp := p.tokens.ExpiresAt
		state.TokenExpiresAt = &exp
	}
	state.HasRefreshToken = p.tokens.RefreshToken != ""
	p.mu.Unlock()

	if p.cfg.HomeDetectionMode == "gps" || p.cfg.HomeDetectionMode == "hybrid" {
		if lat, lon, locTS, locErr := p.fetchLocation(ctx, token); locErr != nil {
			p.logger.Debugf("volvo", "Location API v1 fetch skipped/failed: %v", locErr)
		} else {
			state.Latitude = &lat
			state.Longitude = &lon
			if locTS != nil {
				state.LocationUpdatedAt = locTS
			}
		}
	}

	return state, nil
}

func (p *VolvoPoller) oauthScopes() string {
	if p.cfg.HomeDetectionMode == "gps" || p.cfg.HomeDetectionMode == "hybrid" {
		return defaultVolvoOAuthScopes + " location:read"
	}
	return defaultVolvoOAuthScopes
}

type volvoLocationResponse struct {
	Data struct {
		Geometry struct {
			Type        string    `json:"type"`
			Coordinates []float64 `json:"coordinates"` // GeoJSON order: [lon, lat]
		} `json:"geometry"`
		Properties struct {
			Timestamp string `json:"timestamp"`
		} `json:"properties"`
	} `json:"data"`
}

// fetchLocation calls Volvo Location API v1 (GET /location/v1/vehicles/{vin}/location).
func (p *VolvoPoller) fetchLocation(ctx context.Context, accessToken string) (float64, float64, *time.Time, error) {
	base := strings.TrimRight(p.cfg.VolvoLocationAPIBaseURL, "/")
	if base == "" {
		base = defaultVolvoLocationBaseURL
	}
	endpoint := fmt.Sprintf("%s/vehicles/%s/location", base, url.PathEscape(p.cfg.VolvoVIN))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("vcc-api-key", p.cfg.VolvoAPIKey)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return 0, 0, nil, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return 0, 0, nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return 0, 0, nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed volvoLocationResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return 0, 0, nil, err
	}
	coords := parsed.Data.Geometry.Coordinates
	if len(coords) < 2 {
		return 0, 0, nil, errors.New("location response missing coordinates")
	}
	lon, lat := coords[0], coords[1]
	var ts *time.Time
	if rawTS := strings.TrimSpace(parsed.Data.Properties.Timestamp); rawTS != "" {
		if t, parseErr := time.Parse(time.RFC3339, rawTS); parseErr == nil {
			ts = &t
		}
	}
	return lat, lon, ts, nil
}

// CheckCapabilities performs a best-effort call to Volvo Energy API v2
// /capabilities and logs the result without blocking polling on 403/errors.
func (p *VolvoPoller) CheckCapabilities(ctx context.Context) {
	token, err := p.ensureAccessToken(ctx, false)
	if err != nil {
		p.logger.Debugf("volvo", "Skipping capabilities check: %v", err)
		return
	}
	endpoint := fmt.Sprintf("%s/vehicles/%s/capabilities", p.cfg.VolvoAPIBaseURL, url.PathEscape(p.cfg.VolvoVIN))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("vcc-api-key", p.cfg.VolvoAPIKey)

	resp, err := p.httpClient.Do(req)
	if err != nil {
		p.logger.Debugf("volvo", "Capabilities check failed: %v", err)
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == http.StatusOK {
		p.logger.Infof("volvo", "Volvo Energy API v2 capabilities verified for VIN %s", p.cfg.VolvoVIN)
		p.logger.Debugf("volvo", "Capabilities response: %s", strings.TrimSpace(string(body)))
	} else {
		p.logger.Debugf("volvo", "Capabilities check returned HTTP %d (optional scope energy:capability:read)", resp.StatusCode)
	}
}

// adaptiveInterval selects a 20s poll interval while actively charging,
// the configured active poll interval when plugged/at-home, and backs off
// to a slower 15m idle interval when the vehicle is disconnected/parked.
func (p *VolvoPoller) adaptiveInterval(st VolvoState, homeActive bool) (time.Duration, string) {
	if st.Available && st.ChargingStatus == "CHARGING" {
		chargingInterval := p.cfg.VolvoPollInterval
		if chargingInterval > 20*time.Second || chargingInterval < 10*time.Second {
			chargingInterval = 20 * time.Second
		}
		return chargingInterval, "charging"
	}
	active := p.cfg.VolvoPollInterval
	idle := defaultVolvoIdlePollInterval
	if active > idle {
		idle = active
	}
	isEngaged := homeActive || (st.Available && st.ChargerConnectionStatus == "CONNECTED")
	if isEngaged {
		return active, "active"
	}
	return idle, "idle"
}

func (p *VolvoPoller) Run(ctx context.Context, onUpdate func(VolvoState)) {
	p.RunAdaptive(ctx, nil, onUpdate)
}

func (p *VolvoPoller) RunAdaptive(ctx context.Context, isHomeActive func() bool, onUpdate func(VolvoState)) {
	p.logger.Infof("volvo", "Starting Volvo Energy API v2 poller for VIN %s (active interval: %s, idle backoff: %s)",
		p.cfg.VolvoVIN, p.cfg.VolvoPollInterval, maxDuration(defaultVolvoIdlePollInterval, p.cfg.VolvoPollInterval))

	if p.cfg.VolvoVIN != "" && p.cfg.VolvoAPIKey != "" {
		capCtx, capCancel := context.WithTimeout(ctx, 10*time.Second)
		p.CheckCapabilities(capCtx)
		capCancel()
	}

	var lastState VolvoState
	lastMode := ""

	poll := func() time.Duration {
		// Skip polling cleanly until credentials & token exist (e.g. awaiting OAuth2 UI setup)
		stStatus := p.OAuthStatus()
		if !stStatus.Configured {
			next := 30 * time.Second
			return next
		}

		pollCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()

		st, err := p.PollOnce(pollCtx)
		homeActive := isHomeActive != nil && isHomeActive()
		nextInterval, mode := p.adaptiveInterval(st, homeActive)
		st.PollMode = mode

		if err != nil {
			p.logger.Warnf("volvo", "Poll failed: %v", err)
			nextInterval = p.cfg.VolvoPollInterval
			mode = "active"
			st.PollMode = mode
		} else {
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
			p.logger.Debugf("volvo", "Poll OK (%s/%s): conn=%s charging=%s power=%s soc=%s target=%s eta=%s",
				mode, nextInterval, st.ChargerConnectionStatus, st.ChargingStatus, powerText, socText, targetText, etaText)
		}

		if mode != lastMode && lastMode != "" {
			p.logger.Infof("volvo", "Adaptive polling switched %s -> %s (next poll in %s)", lastMode, mode, nextInterval)
		}
		lastMode = mode
		lastState = st
		_ = lastState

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
			p.logger.Infof("volvo", "Volvo poller stopped")
			return
		case <-p.wakeCh:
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

func maxDuration(a, b time.Duration) time.Duration {
	if a >= b {
		return a
	}
	return b
}
