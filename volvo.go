package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

type VolvoState struct {
	Available               bool       `json:"available"`
	ChargerConnectionStatus string     `json:"charger_connection_status"`
	ChargingStatus          string     `json:"charging_status"`
	ChargingType            string     `json:"charging_type"`
	BatteryChargeLevel      *float64   `json:"battery_charge_level"`
	ElectricRangeKm         *int       `json:"electric_range_km"`
	LastPollAt              *time.Time `json:"last_poll_at"`
	LastSuccessAt           *time.Time `json:"last_success_at"`
	LastError               string     `json:"last_error"`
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
	ElectricRange           *volvoIntResource    `json:"electricRange"`
	ChargerConnectionStatus *volvoStringResource `json:"chargerConnectionStatus"`
	ChargingStatus          *volvoStringResource `json:"chargingStatus"`
	ChargingType            *volvoStringResource `json:"chargingType"`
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

type VolvoPoller struct {
	cfg        Config
	logger     *RingLogger
	httpClient *http.Client

	mu     sync.Mutex
	tokens volvoTokenFile
}

func NewVolvoPoller(cfg Config, logger *RingLogger, client *http.Client) (*VolvoPoller, error) {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}

	p := &VolvoPoller{
		cfg:        cfg,
		logger:     logger,
		httpClient: client,
	}

	if err := p.loadTokens(); err != nil {
		logger.Warnf("volvo", "Could not load %s: %v", cfg.VolvoTokenFile(), err)
	}

	return p, nil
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
	if r := parsed.ChargingType; r != nil && (r.Status == "" || strings.EqualFold(r.Status, "OK")) && r.Value != nil {
		state.ChargingType = strings.ToUpper(strings.TrimSpace(*r.Value))
	}
	if r := parsed.BatteryChargeLevel; r != nil && (r.Status == "" || strings.EqualFold(r.Status, "OK")) && r.Value != nil {
		val := *r.Value
		state.BatteryChargeLevel = &val
	}
	if r := parsed.ElectricRange; r != nil && (r.Status == "" || strings.EqualFold(r.Status, "OK")) && r.Value != nil {
		val := *r.Value
		state.ElectricRangeKm = &val
	}

	return state, nil
}

func (p *VolvoPoller) Run(ctx context.Context, onUpdate func(VolvoState)) {
	p.logger.Infof("volvo", "Starting Volvo Energy API v2 poller for VIN %s (interval: %s)", p.cfg.VolvoVIN, p.cfg.VolvoPollInterval)

	poll := func() {
		pollCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()

		st, err := p.PollOnce(pollCtx)
		if err != nil {
			p.logger.Warnf("volvo", "Poll failed: %v", err)
		} else {
			socText := "N/A"
			if st.BatteryChargeLevel != nil {
				socText = fmt.Sprintf("%.1f%%", *st.BatteryChargeLevel)
			}
			p.logger.Debugf("volvo", "Poll OK: conn=%s charging=%s soc=%s",
				st.ChargerConnectionStatus, st.ChargingStatus, socText)
		}
		if onUpdate != nil {
			onUpdate(st)
		}
	}

	poll()

	ticker := time.NewTicker(p.cfg.VolvoPollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			p.logger.Infof("volvo", "Volvo poller stopped")
			return
		case <-ticker.C:
			poll()
		}
	}
}
