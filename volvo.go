package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultVolvoChargingPollInterval = 20 * time.Second
	defaultVolvoIdlePollInterval     = 15 * time.Minute
	defaultVolvoOAuthScopes          = "openid energy:state:read energy:capability:read"
)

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

type volvoStringResource struct {
	Status    string  `json:"status"`
	Value     *string `json:"value"`
	UpdatedAt string  `json:"updatedAt"`
	Code      string  `json:"code"`
	Message   string  `json:"message"`
}

// VolvoPoller implements CarProvider for the Volvo Energy API v2.
type VolvoPoller struct {
	cfg        Config
	logger     *RingLogger
	httpClient *http.Client
	auth       *oauthTokenStore
	wakeCh     chan struct{}
}

var _ CarProvider = (*VolvoPoller)(nil)

func NewVolvoPoller(cfg Config, logger *RingLogger, client *http.Client) (*VolvoPoller, error) {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}

	p := &VolvoPoller{
		cfg:        cfg,
		logger:     logger,
		httpClient: client,
		wakeCh:     make(chan struct{}, 1),
	}
	p.auth = newOAuthTokenStore(oauthStoreConfig{
		ProviderID:      "volvo",
		DisplayName:     "Volvo",
		LogModule:       "volvo",
		TokenFile:       cfg.VolvoTokenFile(),
		TokenURL:        cfg.VolvoTokenURL,
		AuthEndpoint:    volvoAuthEndpointURL(cfg.VolvoTokenURL),
		Scopes:          defaultVolvoOAuthScopes,
		ClientID:        cfg.VolvoClientID,
		ClientSecret:    cfg.VolvoClientSecret,
		EnvRefreshToken: cfg.VolvoRefreshToken,
		EnvAccessToken:  cfg.VolvoAccessToken,
		UseBasicAuth:    true,
		HashRefreshSeed: false,
		IsConfiguredFunc: func(hasAccess, hasRefresh, hasClient bool) bool {
			return (hasAccess || (hasClient && hasRefresh)) && cfg.VolvoVIN != "" && cfg.VolvoAPIKey != ""
		},
		OnTokenSaved: p.TriggerPoll,
	}, logger, client)

	if err := p.auth.loadTokens(); err != nil && logger != nil {
		logger.Warnf("volvo", "Could not load %s: %v", cfg.VolvoTokenFile(), err)
	}

	return p, nil
}

func volvoAuthEndpointURL(rawTokenURL string) string {
	tokenURL := strings.TrimSpace(rawTokenURL)
	if strings.HasSuffix(tokenURL, "/token") {
		return strings.TrimSuffix(tokenURL, "/token") + "/auth"
	}
	return "https://auth.volvocars.com/realms/volvocars/protocol/openid-connect/auth"
}

func (p *VolvoPoller) ProviderID() string  { return "volvo" }
func (p *VolvoPoller) DisplayName() string { return "Volvo" }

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

func (p *VolvoPoller) OAuthStatus() CarOAuthStatus {
	return p.auth.OAuthStatus()
}

func (p *VolvoPoller) SaveDirectAccessToken(rawToken string) error {
	return p.auth.SaveDirectAccessToken(rawToken)
}

func (p *VolvoPoller) ClearTokens() error {
	return p.auth.ClearTokens()
}

func (p *VolvoPoller) BuildOAuthAuthURL(redirectURI string) (string, string, error) {
	return p.auth.BuildOAuthAuthURL(redirectURI)
}

func (p *VolvoPoller) ExchangeOAuthCode(ctx context.Context, rawInput, redirectURI, providedState string) error {
	return p.auth.ExchangeOAuthCode(ctx, rawInput, redirectURI, providedState)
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

func (p *VolvoPoller) PollOnce(ctx context.Context) (CarState, error) {
	now := time.Now().UTC()
	state := CarState{
		LastPollAt: &now,
	}

	token, err := p.auth.ensureAccessToken(ctx, false)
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
		if !p.auth.canRefresh() {
			errMsg := "Volvo access token expired or invalid (401) — paste a fresh Test Access Token in Car Account Setup or connect via OAuth2"
			state.LastError = errMsg
			return state, &apiHTTPStatusError{StatusCode: http.StatusUnauthorized, Message: errMsg}
		}
		if p.logger != nil {
			p.logger.Warnf("volvo", "Energy API returned 401; attempting OAuth2 token refresh")
		}
		refreshedToken, refreshErr := p.auth.ensureAccessToken(ctx, true)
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
		return state, &apiHTTPStatusError{
			StatusCode: resp.StatusCode,
			RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After")),
			Message:    errMsg,
		}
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
		state.ChargingStatus = normalizeVolvoChargingStatus(*r.Value)
	}
	if state.ChargingStatus == "" {
		if r := parsed.ChargingSystemStatus; r != nil && (r.Status == "" || strings.EqualFold(r.Status, "OK")) && r.Value != nil {
			state.ChargingStatus = normalizeVolvoChargingStatus(*r.Value)
		}
	}
	if state.ChargingStatus == "" {
		if r := parsed.ChargerPowerStatus; r != nil && (r.Status == "" || strings.EqualFold(r.Status, "OK")) && r.Value != nil {
			state.ChargingStatus = normalizeVolvoChargingStatus(*r.Value)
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
		if strings.EqualFold(strings.TrimSpace(r.Unit), "kW") {
			val *= 1000.0
		}
		state.ChargingPowerW = &val
	}
	// Normalize wallbox-paused state where chargingStatus stays CHARGING while
	// chargerPowerStatus indicates no power is available and power is 0/absent.
	if r := parsed.ChargerPowerStatus; r != nil && (r.Status == "" || strings.EqualFold(r.Status, "OK")) && r.Value != nil {
		pwrStatus := strings.ToUpper(strings.TrimSpace(*r.Value))
		if (pwrStatus == "NO_POWER_AVAILABLE" || pwrStatus == "NOT_PROVIDING_POWER") &&
			state.ChargingStatus == "CHARGING" &&
			(state.ChargingPowerW == nil || *state.ChargingPowerW <= 0) {
			state.ChargingStatus = "PAUSED"
		}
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
	if p.logger != nil {
		p.logger.Debugf("volvo", "Raw energy state: %s", strings.TrimSpace(string(body)))
	}

	state.TokenExpiresAt, state.HasRefreshToken = p.auth.tokenMetadata()
	return state, nil
}

// CheckCapabilities performs a best-effort call to Volvo Energy API v2
// /capabilities and logs the result without blocking polling on 403/errors.
func (p *VolvoPoller) CheckCapabilities(ctx context.Context) {
	token, err := p.auth.ensureAccessToken(ctx, false)
	if err != nil {
		if p.logger != nil {
			p.logger.Debugf("volvo", "Skipping capabilities check: %v", err)
		}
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
		if p.logger != nil {
			p.logger.Debugf("volvo", "Capabilities check failed: %v", err)
		}
		return
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if p.logger != nil {
		if resp.StatusCode == http.StatusOK {
			p.logger.Infof("volvo", "Volvo Energy API v2 capabilities verified for VIN %s", p.cfg.VolvoVIN)
			p.logger.Debugf("volvo", "Capabilities response: %s", strings.TrimSpace(string(body)))
		} else {
			p.logger.Debugf("volvo", "Capabilities check returned HTTP %d (optional scope energy:capability:read)", resp.StatusCode)
		}
	}
}

// normalizeVolvoChargingStatus maps Volvo Energy API v2 status variants onto
// canonical uppercase states so chargingSystemStatus/chargerPowerStatus values
// trigger the 20s charging poll reliably.
func normalizeVolvoChargingStatus(raw string) string {
	switch s := strings.ToUpper(strings.TrimSpace(raw)); s {
	case "CHARGING", "CHARGING_SYSTEM_CHARGING", "PROVIDING_POWER":
		return "CHARGING"
	case "IDLE", "CHARGING_SYSTEM_IDLE":
		return "IDLE"
	case "DONE", "CHARGING_SYSTEM_DONE", "CHARGING_SYSTEM_FULLY_CHARGED":
		return "DONE"
	case "PAUSED", "CHARGING_SYSTEM_PAUSED", "SCHEDULED", "CHARGING_SYSTEM_SCHEDULED":
		return "PAUSED"
	default:
		return s
	}
}

// adaptiveInterval always selects a 20s poll interval while actively charging,
// the configured active poll interval when plugged/at-home, and backs off
// to a slower 15m idle interval when the vehicle is disconnected/parked.
func (p *VolvoPoller) adaptiveInterval(st CarState, homeActive bool) (time.Duration, string) {
	if st.Available && st.ChargingStatus == "CHARGING" {
		return defaultVolvoChargingPollInterval, "charging"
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

func (p *VolvoPoller) Run(ctx context.Context, onUpdate func(CarState)) {
	p.RunAdaptive(ctx, nil, onUpdate)
}

func (p *VolvoPoller) RunAdaptive(ctx context.Context, isHomeActive func() bool, onUpdate func(CarState)) {
	if p.logger != nil {
		p.logger.Infof("volvo", "Starting Volvo Energy API v2 poller for VIN %s (charging interval: %s, active interval: %s, idle backoff: %s)",
			p.cfg.VolvoVIN, defaultVolvoChargingPollInterval, p.cfg.VolvoPollInterval, maxDuration(defaultVolvoIdlePollInterval, p.cfg.VolvoPollInterval))
	}

	if p.cfg.VolvoVIN != "" && p.cfg.VolvoAPIKey != "" {
		capCtx, capCancel := context.WithTimeout(ctx, 10*time.Second)
		p.CheckCapabilities(capCtx)
		capCancel()
	}

	runAdaptiveCarPoller(ctx, p, p.logger, p.wakeCh, p.cfg.VolvoPollInterval, p.adaptiveInterval, isHomeActive, onUpdate)
}

func maxDuration(a, b time.Duration) time.Duration {
	if a >= b {
		return a
	}
	return b
}
