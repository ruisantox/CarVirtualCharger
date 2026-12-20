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
	defaultTeslaOAuthScopes     = "openid offline_access vehicle_device_data vehicle_charging_cmds"
	defaultTeslaIdlePollInterval = 15 * time.Minute
)

type teslaTokenFile struct {
	AccessToken      string    `json:"access_token,omitempty"`
	RefreshToken     string    `json:"refresh_token,omitempty"`
	TokenType        string    `json:"token_type,omitempty"`
	ExpiresAt        time.Time `json:"expires_at,omitempty"`
	UpdatedAt        time.Time `json:"updated_at,omitempty"`
	SourceRefreshTag string    `json:"source_refresh_tag,omitempty"`
}

type teslaOAuthResponse struct {
	AccessToken      string `json:"access_token"`
	RefreshToken     string `json:"refresh_token"`
	TokenType        string `json:"token_type"`
	ExpiresIn        int64  `json:"expires_in"`
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
}

type teslaVehicleDataResponse struct {
	Response struct {
		ChargeState struct {
			BatteryLevel           *float64 `json:"battery_level"`
			BatteryRange           *float64 `json:"battery_range"`
			ChargingState          string   `json:"charging_state"`
			ChargeLimitSoC         *float64 `json:"charge_limit_soc"`
			TimeToFullCharge       *float64 `json:"time_to_full_charge"`
			ChargerPower           *float64 `json:"charger_power"`
			ChargeCurrentRequest   *float64 `json:"charge_current_request"`
			FastChargerPresent     bool     `json:"fast_charger_present"`
			ConnChargeCable        string   `json:"conn_charge_cable"`
		} `json:"charge_state"`
	} `json:"response"`
	Error string `json:"error"`
}

// TeslaPoller polls the official Tesla Fleet API for charge_state telemetry,
// emitting normalized VolvoState structs so telemetry fusion and EEBUS mapping
// work identically across car providers.
type TeslaPoller struct {
	cfg        Config
	logger     *RingLogger
	httpClient *http.Client

	mu            sync.Mutex
	tokens        teslaTokenFile
	pendingStates map[string]pendingOAuthSession
	triggerCh     chan struct{}
}

func NewTeslaPoller(cfg Config, logger *RingLogger, httpClient *http.Client) (*TeslaPoller, error) {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	p := &TeslaPoller{
		cfg:           cfg,
		logger:        logger,
		httpClient:    httpClient,
		pendingStates: make(map[string]pendingOAuthSession),
		triggerCh:     make(chan struct{}, 1),
	}
	if err := p.loadTokens(); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *TeslaPoller) TriggerPoll() {
	select {
	case p.triggerCh <- struct{}{}:
	default:
	}
}

func (p *TeslaPoller) OAuthStatus() VolvoOAuthStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	hasCreds := p.cfg.TeslaClientID != "" && p.cfg.TeslaClientSecret != ""
	hasRefresh := p.tokens.RefreshToken != ""
	hasAccess := p.tokens.AccessToken != ""
	var expiresAt *time.Time
	if !p.tokens.ExpiresAt.IsZero() {
		t := p.tokens.ExpiresAt
		expiresAt = &t
	}
	return VolvoOAuthStatus{
		Configured:      hasAccess || (hasRefresh && hasCreds),
		HasClientCreds:  hasCreds,
		HasRefreshToken: hasRefresh,
		HasAccessToken:  hasAccess,
		TokenExpiresAt:  expiresAt,
		AuthEndpoint:    p.cfg.TeslaAuthURL,
		Scopes:          defaultTeslaOAuthScopes,
	}
}

func (p *TeslaPoller) SaveDirectAccessToken(rawToken string) error {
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
		return fmt.Errorf("persist Tesla access token: %w", err)
	}

	p.logger.Infof("tesla", "Saved direct Tesla access token via Web UI; triggering poll")
	p.TriggerPoll()
	return nil
}

func (p *TeslaPoller) ClearTokens() error {
	p.mu.Lock()
	p.tokens = teslaTokenFile{}
	p.pendingStates = make(map[string]pendingOAuthSession)
	p.mu.Unlock()

	if err := os.Remove(p.cfg.TeslaTokenFile()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove Tesla token file: %w", err)
	}
	p.logger.Infof("tesla", "Cleared stored Tesla tokens (memory and tesla_token.json)")
	return nil
}

func (p *TeslaPoller) BuildOAuthAuthURL(redirectURI string) (string, string, error) {
	if p.cfg.TeslaClientID == "" || p.cfg.TeslaClientSecret == "" {
		return "", "", errors.New("TESLA_CLIENT_ID and TESLA_CLIENT_SECRET must be configured first")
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
	q.Set("response_type", "code")
	q.Set("client_id", p.cfg.TeslaClientID)
	q.Set("redirect_uri", redirectURI)
	q.Set("scope", defaultTeslaOAuthScopes)
	q.Set("state", state)
	q.Set("code_challenge", codeChallenge)
	q.Set("code_challenge_method", "S256")

	return p.cfg.TeslaAuthURL + "?" + q.Encode(), state, nil
}

func (p *TeslaPoller) ExchangeOAuthCode(ctx context.Context, rawInput, redirectURI, providedState string) error {
	if p.cfg.TeslaClientID == "" || p.cfg.TeslaClientSecret == "" {
		return errors.New("TESLA_CLIENT_ID and TESLA_CLIENT_SECRET must be configured first")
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
	if strings.Contains(rawInput, "://") || strings.Contains(rawInput, "code=") {
		parsed, err := url.Parse(rawInput)
		if err == nil {
			q := parsed.Query()
			if c := strings.TrimSpace(q.Get("code")); c != "" {
				code = c
			}
			if s := strings.TrimSpace(q.Get("state")); s != "" {
				state = s
			}
		}
	}
	if state == "" {
		return errors.New("missing OAuth2 state; paste the full redirected callback URL or generate a new login link")
	}

	now := time.Now().UTC()
	p.mu.Lock()
	entry, ok := p.pendingStates[state]
	if !ok || now.After(entry.expiresAt) {
		delete(p.pendingStates, state)
		p.mu.Unlock()
		return errors.New("OAuth2 state is invalid or expired; generate a new login link and try again")
	}
	delete(p.pendingStates, state)
	p.mu.Unlock()

	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("client_id", p.cfg.TeslaClientID)
	form.Set("client_secret", p.cfg.TeslaClientSecret)
	form.Set("code", code)
	form.Set("redirect_uri", redirectURI)
	form.Set("audience", p.cfg.TeslaAPIBaseURL)
	if entry.verifier != "" {
		form.Set("code_verifier", entry.verifier)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.TeslaTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("build Tesla token exchange request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("Tesla token exchange failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read Tesla token exchange response: %w", err)
	}
	var tokenResp teslaOAuthResponse
	_ = json.Unmarshal(body, &tokenResp)
	if resp.StatusCode != http.StatusOK {
		detail := strings.TrimSpace(string(body))
		if tokenResp.Error != "" {
			detail = tokenResp.Error
			if tokenResp.ErrorDescription != "" {
				detail += ": " + tokenResp.ErrorDescription
			}
		}
		return fmt.Errorf("Tesla token exchange HTTP %d: %s", resp.StatusCode, detail)
	}
	if tokenResp.AccessToken == "" {
		return errors.New("Tesla token exchange response missing access_token")
	}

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
		p.tokens.ExpiresAt = time.Now().UTC().Add(time.Duration(tokenResp.ExpiresIn) * time.Second)
	}
	p.tokens.UpdatedAt = time.Now().UTC()
	p.tokens.SourceRefreshTag = "oauth-ui"
	err = p.saveTokensLocked()
	p.mu.Unlock()
	if err != nil {
		return fmt.Errorf("persist Tesla token: %w", err)
	}

	p.logger.Infof("tesla", "Tesla Fleet API OAuth2 connected; tokens persisted to tesla_token.json (0600)")
	p.TriggerPoll()
	return nil
}

func (p *TeslaPoller) loadTokens() error {
	raw, err := os.ReadFile(p.cfg.TeslaTokenFile())
	if err == nil {
		var saved teslaTokenFile
		if unmarshalErr := json.Unmarshal(raw, &saved); unmarshalErr == nil {
			p.tokens = saved
		} else {
			p.logger.Warnf("tesla", "Ignoring corrupt tesla_token.json: %v", unmarshalErr)
		}
	}

	if p.cfg.TeslaRefreshToken != "" {
		sum := sha256.Sum256([]byte(p.cfg.TeslaRefreshToken))
		tag := hex.EncodeToString(sum[:8])
		if p.tokens.RefreshToken == "" || p.tokens.SourceRefreshTag != tag {
			p.tokens.RefreshToken = p.cfg.TeslaRefreshToken
			p.tokens.SourceRefreshTag = tag
			p.tokens.AccessToken = ""
			p.tokens.ExpiresAt = time.Time{}
		}
	}
	if p.cfg.TeslaAccessToken != "" && p.tokens.RefreshToken == "" {
		p.tokens.AccessToken = p.cfg.TeslaAccessToken
		p.tokens.TokenType = "Bearer"
	}
	return nil
}

func (p *TeslaPoller) saveTokensLocked() error {
	encoded, err := json.MarshalIndent(p.tokens, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(p.cfg.TeslaTokenFile(), encoded, 0o600)
}

func (p *TeslaPoller) canRefreshLocked() bool {
	return p.tokens.RefreshToken != "" && p.cfg.TeslaClientID != "" && p.cfg.TeslaClientSecret != ""
}

func (p *TeslaPoller) ensureAccessToken(ctx context.Context, forceRefresh bool) (string, error) {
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
		return "", errors.New("no valid Tesla access token and refresh credentials unavailable")
	}
	if err := p.refreshTokenLocked(ctx); err != nil {
		return "", err
	}
	return p.tokens.AccessToken, nil
}

func (p *TeslaPoller) refreshTokenLocked(ctx context.Context) error {
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("client_id", p.cfg.TeslaClientID)
	form.Set("refresh_token", p.tokens.RefreshToken)

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.cfg.TeslaTokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("build Tesla token refresh request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("Tesla token refresh failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read Tesla token refresh response: %w", err)
	}
	var tokenResp teslaOAuthResponse
	_ = json.Unmarshal(body, &tokenResp)
	if resp.StatusCode != http.StatusOK {
		detail := strings.TrimSpace(string(body))
		if tokenResp.Error != "" {
			detail = tokenResp.Error
			if tokenResp.ErrorDescription != "" {
				detail += ": " + tokenResp.ErrorDescription
			}
		}
		return fmt.Errorf("Tesla token refresh HTTP %d: %s", resp.StatusCode, detail)
	}
	if tokenResp.AccessToken == "" {
		return errors.New("Tesla token refresh response missing access_token")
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
	}
	p.tokens.UpdatedAt = now
	if err := p.saveTokensLocked(); err != nil {
		return fmt.Errorf("persist rotated Tesla token: %w", err)
	}
	return nil
}

func (p *TeslaPoller) PollOnce(ctx context.Context) (VolvoState, error) {
	now := time.Now().UTC()
	token, err := p.ensureAccessToken(ctx, false)
	if err != nil {
		return VolvoState{LastPollAt: &now, LastError: err.Error()}, err
	}

	st, statusCode, err := p.fetchChargeState(ctx, token)
	if statusCode == http.StatusUnauthorized {
		token, refreshErr := p.ensureAccessToken(ctx, true)
		if refreshErr != nil {
			now = time.Now().UTC()
			return VolvoState{LastPollAt: &now, LastError: refreshErr.Error()}, refreshErr
		}
		st, _, err = p.fetchChargeState(ctx, token)
	}
	if err != nil {
		now = time.Now().UTC()
		st.LastPollAt = &now
		st.LastError = err.Error()
		return st, err
	}
	return st, nil
}

func (p *TeslaPoller) fetchChargeState(ctx context.Context, accessToken string) (VolvoState, int, error) {
	endpoint := fmt.Sprintf("%s/api/1/vehicles/%s/vehicle_data?endpoints=charge_state", p.cfg.TeslaAPIBaseURL, url.PathEscape(p.cfg.TeslaVIN))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return VolvoState{}, 0, fmt.Errorf("build Tesla vehicle_data request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return VolvoState{}, 0, fmt.Errorf("Tesla vehicle_data request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return VolvoState{}, resp.StatusCode, fmt.Errorf("read Tesla vehicle_data response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return VolvoState{}, resp.StatusCode, fmt.Errorf("Tesla vehicle_data HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var payload teslaVehicleDataResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return VolvoState{}, resp.StatusCode, fmt.Errorf("decode Tesla vehicle_data response: %w", err)
	}

	cs := payload.Response.ChargeState
	now := time.Now().UTC()
	st := VolvoState{
		Available:               true,
		LastPollAt:              &now,
		LastSuccessAt:           &now,
		ChargerConnectionStatus: "DISCONNECTED",
		ChargingStatus:          "IDLE",
		ChargingType:            "NONE",
	}

	switch strings.ToLower(strings.TrimSpace(cs.ChargingState)) {
	case "charging":
		st.ChargerConnectionStatus = "CONNECTED"
		st.ChargingStatus = "CHARGING"
		if cs.FastChargerPresent {
			st.ChargingType = "DC"
		} else {
			st.ChargingType = "AC"
		}
	case "complete":
		st.ChargerConnectionStatus = "CONNECTED"
		st.ChargingStatus = "DONE"
	case "stopped", "nopower", "starting":
		st.ChargerConnectionStatus = "CONNECTED"
		st.ChargingStatus = "IDLE"
	case "disconnected":
		st.ChargerConnectionStatus = "DISCONNECTED"
		st.ChargingStatus = "IDLE"
	default:
		if cs.ConnChargeCable != "" && cs.ConnChargeCable != "<invalid>" {
			st.ChargerConnectionStatus = "CONNECTED"
		}
	}

	if cs.BatteryLevel != nil {
		v := *cs.BatteryLevel
		st.BatteryChargeLevel = &v
	}
	if cs.BatteryRange != nil {
		km := int(math.Round(*cs.BatteryRange * 1.60934))
		st.ElectricRangeKm = &km
	}
	if cs.ChargeLimitSoC != nil {
		v := int(math.Round(*cs.ChargeLimitSoC))
		st.TargetSocPercent = &v
	}
	if cs.TimeToFullCharge != nil {
		mins := int(math.Round(*cs.TimeToFullCharge * 60))
		st.EstimatedChargeMinutes = &mins
	}
	if cs.ChargerPower != nil {
		watts := *cs.ChargerPower * 1000.0
		st.ChargingPowerW = &watts
	}
	if cs.ChargeCurrentRequest != nil {
		amps := int(math.Round(*cs.ChargeCurrentRequest))
		st.ChargingCurrentLimitA = &amps
	}
	return st, resp.StatusCode, nil
}

func (p *TeslaPoller) adaptiveInterval(st VolvoState, homeActive bool) (time.Duration, string) {
	activeInterval := p.cfg.TeslaPollInterval
	if activeInterval < 10*time.Second {
		activeInterval = 10 * time.Second
	}
	if homeActive || strings.EqualFold(st.ChargingStatus, "CHARGING") || strings.EqualFold(st.ChargerConnectionStatus, "CONNECTED") {
		return activeInterval, "active"
	}
	return defaultTeslaIdlePollInterval, "idle"
}

func (p *TeslaPoller) RunAdaptive(ctx context.Context, homeActiveFn func() bool, onUpdate func(VolvoState)) {
	p.logger.Infof("tesla", "Starting Tesla Fleet API poller for VIN %s (region: %s, active: %s, idle: %s)", p.cfg.TeslaVIN, p.cfg.TeslaRegion, p.cfg.TeslaPollInterval, defaultTeslaIdlePollInterval)
	var lastState VolvoState
	for {
		st, err := p.PollOnce(ctx)
		if err != nil {
			p.logger.Warnf("tesla", "Poll failed: %v", err)
		} else {
			lastState = st
		}
		homeActive := homeActiveFn != nil && homeActiveFn()
		interval, mode := p.adaptiveInterval(lastState, homeActive)
		st.PollMode = mode
		if onUpdate != nil {
			onUpdate(st)
		}

		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-p.triggerCh:
			timer.Stop()
		case <-timer.C:
		}
	}
}
