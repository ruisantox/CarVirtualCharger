package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	defaultTeslaOAuthScopes      = "openid offline_access vehicle_device_data vehicle_charging_cmds"
	defaultTeslaIdlePollInterval = 15 * time.Minute
)

type teslaVehicleDataResponse struct {
	Response struct {
		ChargeState struct {
			BatteryLevel         *float64 `json:"battery_level"`
			BatteryRange         *float64 `json:"battery_range"`
			ChargingState        string   `json:"charging_state"`
			ChargeLimitSoC       *float64 `json:"charge_limit_soc"`
			TimeToFullCharge     *float64 `json:"time_to_full_charge"`
			ChargerPower         *float64 `json:"charger_power"`
			ChargeCurrentRequest *float64 `json:"charge_current_request"`
			FastChargerPresent   bool     `json:"fast_charger_present"`
			ConnChargeCable      string   `json:"conn_charge_cable"`
		} `json:"charge_state"`
	} `json:"response"`
	Error string `json:"error"`
}

// TeslaPoller implements CarProvider for the official Tesla Fleet API, emitting
// normalized CarState structs so telemetry fusion and EEBUS mapping work
// identically across car providers.
type TeslaPoller struct {
	cfg        Config
	logger     *RingLogger
	httpClient *http.Client
	auth       *oauthTokenStore
	triggerCh  chan struct{}
}

var _ CarProvider = (*TeslaPoller)(nil)

func NewTeslaPoller(cfg Config, logger *RingLogger, httpClient *http.Client) (*TeslaPoller, error) {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	p := &TeslaPoller{
		cfg:        cfg,
		logger:     logger,
		httpClient: httpClient,
		triggerCh:  make(chan struct{}, 1),
	}
	p.auth = newOAuthTokenStore(oauthStoreConfig{
		ProviderID:      "tesla",
		DisplayName:     "Tesla",
		LogModule:       "tesla",
		TokenFile:       cfg.TeslaTokenFile(),
		TokenURL:        cfg.TeslaTokenURL,
		AuthEndpoint:    cfg.TeslaAuthURL,
		Scopes:          defaultTeslaOAuthScopes,
		Audience:        cfg.TeslaAPIBaseURL,
		ClientID:        cfg.TeslaClientID,
		ClientSecret:    cfg.TeslaClientSecret,
		EnvRefreshToken: cfg.TeslaRefreshToken,
		EnvAccessToken:  cfg.TeslaAccessToken,
		UseBasicAuth:    false,
		HashRefreshSeed: true,
		OnTokenSaved:    p.TriggerPoll,
	}, logger, httpClient)

	if err := p.auth.loadTokens(); err != nil {
		return nil, err
	}
	return p, nil
}

func (p *TeslaPoller) ProviderID() string  { return "tesla" }
func (p *TeslaPoller) DisplayName() string { return "Tesla" }

func (p *TeslaPoller) TriggerPoll() {
	if p == nil || p.triggerCh == nil {
		return
	}
	select {
	case p.triggerCh <- struct{}{}:
	default:
	}
}

func (p *TeslaPoller) OAuthStatus() CarOAuthStatus {
	return p.auth.OAuthStatus()
}

func (p *TeslaPoller) SaveDirectAccessToken(rawToken string) error {
	return p.auth.SaveDirectAccessToken(rawToken)
}

func (p *TeslaPoller) ClearTokens() error {
	return p.auth.ClearTokens()
}

func (p *TeslaPoller) BuildOAuthAuthURL(redirectURI string) (string, string, error) {
	return p.auth.BuildOAuthAuthURL(redirectURI)
}

func (p *TeslaPoller) ExchangeOAuthCode(ctx context.Context, rawInput, redirectURI, providedState string) error {
	return p.auth.ExchangeOAuthCode(ctx, rawInput, redirectURI, providedState)
}

func (p *TeslaPoller) PollOnce(ctx context.Context) (CarState, error) {
	now := time.Now().UTC()
	token, err := p.auth.ensureAccessToken(ctx, false)
	if err != nil {
		return CarState{LastPollAt: &now, LastError: err.Error()}, err
	}

	st, statusCode, err := p.fetchChargeState(ctx, token)
	if statusCode == http.StatusUnauthorized {
		if !p.auth.canRefresh() {
			errMsg := "Tesla access token expired or invalid (401) — paste a fresh access token in Car Account Setup or connect via OAuth2"
			now = time.Now().UTC()
			return CarState{LastPollAt: &now, LastError: errMsg}, &apiHTTPStatusError{StatusCode: http.StatusUnauthorized, Message: errMsg}
		}
		if p.logger != nil {
			p.logger.Warnf("tesla", "Fleet API returned 401; attempting OAuth2 token refresh")
		}
		token, refreshErr := p.auth.ensureAccessToken(ctx, true)
		if refreshErr != nil {
			now = time.Now().UTC()
			return CarState{LastPollAt: &now, LastError: refreshErr.Error()}, refreshErr
		}
		st, _, err = p.fetchChargeState(ctx, token)
	}
	if err != nil {
		now = time.Now().UTC()
		st.LastPollAt = &now
		st.LastError = err.Error()
		return st, err
	}
	st.TokenExpiresAt, st.HasRefreshToken = p.auth.tokenMetadata()
	return st, nil
}

func (p *TeslaPoller) fetchChargeState(ctx context.Context, accessToken string) (CarState, int, error) {
	endpoint := fmt.Sprintf("%s/api/1/vehicles/%s/vehicle_data?endpoints=charge_state", p.cfg.TeslaAPIBaseURL, url.PathEscape(p.cfg.TeslaVIN))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return CarState{}, 0, fmt.Errorf("build Tesla vehicle_data request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+accessToken)
	req.Header.Set("Accept", "application/json")

	resp, err := p.httpClient.Do(req)
	if err != nil {
		return CarState{}, 0, fmt.Errorf("Tesla vehicle_data request failed: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return CarState{}, resp.StatusCode, fmt.Errorf("read Tesla vehicle_data response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return CarState{}, resp.StatusCode, &apiHTTPStatusError{
			StatusCode: resp.StatusCode,
			RetryAfter: parseRetryAfter(resp.Header.Get("Retry-After")),
			Message:    fmt.Sprintf("Tesla vehicle_data HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body))),
		}
	}

	var payload teslaVehicleDataResponse
	if err := json.Unmarshal(body, &payload); err != nil {
		return CarState{}, resp.StatusCode, fmt.Errorf("decode Tesla vehicle_data response: %w", err)
	}

	cs := payload.Response.ChargeState
	now := time.Now().UTC()
	st := CarState{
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

func (p *TeslaPoller) adaptiveInterval(st CarState, homeActive bool) (time.Duration, string) {
	activeInterval := p.cfg.TeslaPollInterval
	if activeInterval < 10*time.Second {
		activeInterval = 10 * time.Second
	}
	idle := defaultTeslaIdlePollInterval
	if activeInterval > idle {
		idle = activeInterval
	}
	if st.Available && strings.EqualFold(st.ChargingStatus, "CHARGING") {
		chargingInterval := activeInterval
		if chargingInterval > 20*time.Second {
			chargingInterval = 20 * time.Second
		}
		return chargingInterval, "charging"
	}
	if homeActive || (st.Available && strings.EqualFold(st.ChargerConnectionStatus, "CONNECTED")) {
		return activeInterval, "active"
	}
	return idle, "idle"
}

func (p *TeslaPoller) RunAdaptive(ctx context.Context, homeActiveFn func() bool, onUpdate func(CarState)) {
	if p.logger != nil {
		p.logger.Infof("tesla", "Starting Tesla Fleet API poller for VIN %s (region: %s, active: %s, idle: %s)",
			p.cfg.TeslaVIN, p.cfg.TeslaRegion, p.cfg.TeslaPollInterval, maxDuration(defaultTeslaIdlePollInterval, p.cfg.TeslaPollInterval))
	}
	runAdaptiveCarPoller(ctx, p, p.logger, p.triggerCh, p.cfg.TeslaPollInterval, p.adaptiveInterval, homeActiveFn, onUpdate)
}
