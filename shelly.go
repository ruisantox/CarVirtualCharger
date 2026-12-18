package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type ShellyState struct {
	Available      bool               `json:"available"`
	PowerW         float64            `json:"power_w"`
	TotalEnergyWh  float64            `json:"total_energy_wh"`
	PhasePowersW   map[string]float64 `json:"phase_powers_w"`
	PhaseCurrentsA map[string]float64 `json:"phase_currents_a"`
	PhaseVoltagesV map[string]float64 `json:"phase_voltages_v"`
	SinglePhase    bool               `json:"single_phase"`
	LastPollAt     *time.Time         `json:"last_poll_at"`
	LastSuccessAt  *time.Time         `json:"last_success_at"`
	LastError      string             `json:"last_error"`
}

type shellyEM3Status struct {
	TotalActPower float64 `json:"total_act_power"`
	AActPower     float64 `json:"a_act_power"`
	BActPower     float64 `json:"b_act_power"`
	CActPower     float64 `json:"c_act_power"`
	ACurrent      float64 `json:"a_current"`
	BCurrent      float64 `json:"b_current"`
	CCurrent      float64 `json:"c_current"`
	AVoltage      float64 `json:"a_voltage"`
	BVoltage      float64 `json:"b_voltage"`
	CVoltage      float64 `json:"c_voltage"`
}

type shellyEMDataStatus struct {
	TotalAct float64 `json:"total_act"`
}

type shellyEM1Status struct {
	ActPower float64 `json:"act_power"`
	Current  float64 `json:"current"`
	Voltage  float64 `json:"voltage"`
}

type shellyEM1DataStatus struct {
	TotalAct float64 `json:"total_act"`
}

type ShellyPoller struct {
	cfg        Config
	logger     *RingLogger
	httpClient *http.Client
	endpoint   string
}

func NewShellyPoller(cfg Config, logger *RingLogger, client *http.Client) *ShellyPoller {
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Second}
	}

	target := strings.TrimSpace(cfg.ShellyIP)
	target = strings.TrimRight(target, "/")
	if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		target = "http://" + target
	}

	return &ShellyPoller{
		cfg:        cfg,
		logger:     logger,
		httpClient: client,
		endpoint:   target + "/rpc/Shelly.GetStatus",
	}
}

func (p *ShellyPoller) PollOnce(ctx context.Context) (ShellyState, error) {
	now := time.Now().UTC()
	state := ShellyState{
		SinglePhase:    p.cfg.ShellySinglePhase,
		PhasePowersW:   make(map[string]float64),
		PhaseCurrentsA: make(map[string]float64),
		PhaseVoltagesV: make(map[string]float64),
		LastPollAt:     &now,
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.endpoint, nil)
	if err != nil {
		state.LastError = err.Error()
		return state, err
	}
	req.Header.Set("Accept", "application/json")
	if p.cfg.ShellyUsername != "" || p.cfg.ShellyPassword != "" {
		user := p.cfg.ShellyUsername
		if user == "" {
			user = "admin"
		}
		req.SetBasicAuth(user, p.cfg.ShellyPassword)
	}

	resp, err := p.httpClient.Do(req)
	if err != nil {
		state.LastError = err.Error()
		return state, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		state.LastError = err.Error()
		return state, err
	}

	if resp.StatusCode != http.StatusOK {
		errMsg := fmt.Sprintf("Shelly RPC HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		state.LastError = errMsg
		return state, errors.New(errMsg)
	}

	var rawMap map[string]json.RawMessage
	if err := json.Unmarshal(body, &rawMap); err != nil {
		errMsg := fmt.Sprintf("decode Shelly RPC JSON: %v", err)
		state.LastError = errMsg
		return state, errors.New(errMsg)
	}

	if p.cfg.ShellySinglePhase {
		emKey := fmt.Sprintf("em1:%d", p.cfg.ShellyPhaseChannel)
		emDataKey := fmt.Sprintf("em1data:%d", p.cfg.ShellyPhaseChannel)

		rawEM, ok := rawMap[emKey]
		if !ok {
			errMsg := fmt.Sprintf("Shelly response missing single-phase key %q (check SHELLY_SINGLE_PHASE/SHELLY_PHASE_CHANNEL)", emKey)
			state.LastError = errMsg
			return state, errors.New(errMsg)
		}
		var em1 shellyEM1Status
		if err := json.Unmarshal(rawEM, &em1); err != nil {
			errMsg := fmt.Sprintf("decode %s: %v", emKey, err)
			state.LastError = errMsg
			return state, errors.New(errMsg)
		}
		state.PowerW = em1.ActPower
		state.PhasePowersW["a"] = em1.ActPower
		state.PhaseCurrentsA["a"] = em1.Current
		state.PhaseVoltagesV["a"] = em1.Voltage

		if rawData, hasData := rawMap[emDataKey]; hasData {
			var em1Data shellyEM1DataStatus
			if err := json.Unmarshal(rawData, &em1Data); err != nil {
				errMsg := fmt.Sprintf("decode %s: %v", emDataKey, err)
				state.LastError = errMsg
				return state, errors.New(errMsg)
			}
			state.TotalEnergyWh = em1Data.TotalAct
		}
	} else {
		rawEM, ok := rawMap["em:0"]
		if !ok {
			errMsg := `Shelly response missing 3-phase key "em:0" (check SHELLY_SINGLE_PHASE profile)`
			state.LastError = errMsg
			return state, errors.New(errMsg)
		}
		var em shellyEM3Status
		if err := json.Unmarshal(rawEM, &em); err != nil {
			errMsg := fmt.Sprintf("decode em:0: %v", err)
			state.LastError = errMsg
			return state, errors.New(errMsg)
		}
		state.PowerW = em.TotalActPower
		state.PhasePowersW["a"] = em.AActPower
		state.PhasePowersW["b"] = em.BActPower
		state.PhasePowersW["c"] = em.CActPower
		state.PhaseCurrentsA["a"] = em.ACurrent
		state.PhaseCurrentsA["b"] = em.BCurrent
		state.PhaseCurrentsA["c"] = em.CCurrent
		state.PhaseVoltagesV["a"] = em.AVoltage
		state.PhaseVoltagesV["b"] = em.BVoltage
		state.PhaseVoltagesV["c"] = em.CVoltage

		if rawData, hasData := rawMap["emdata:0"]; hasData {
			var emData shellyEMDataStatus
			if err := json.Unmarshal(rawData, &emData); err != nil {
				errMsg := fmt.Sprintf("decode emdata:0: %v", err)
				state.LastError = errMsg
				return state, errors.New(errMsg)
			}
			state.TotalEnergyWh = emData.TotalAct
		}
	}

	successAt := time.Now().UTC()
	state.Available = true
	state.LastSuccessAt = &successAt
	return state, nil
}

func (p *ShellyPoller) Run(ctx context.Context, onUpdate func(ShellyState)) {
	profile := "3-phase"
	if p.cfg.ShellySinglePhase {
		profile = fmt.Sprintf("single-phase(ch=%d)", p.cfg.ShellyPhaseChannel)
	}
	p.logger.Infof("shelly", "Starting Shelly Pro 3EM poller at %s (%s, interval: %s)", p.endpoint, profile, p.cfg.ShellyPollInterval)

	poll := func() {
		pollCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
		defer cancel()

		st, err := p.PollOnce(pollCtx)
		if err != nil {
			p.logger.Warnf("shelly", "Poll failed: %v", err)
		} else {
			p.logger.Debugf("shelly", "Poll OK: power=%.1fW total=%.1fWh", st.PowerW, st.TotalEnergyWh)
		}
		if onUpdate != nil {
			onUpdate(st)
		}
	}

	poll()

	ticker := time.NewTicker(p.cfg.ShellyPollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			p.logger.Infof("shelly", "Shelly poller stopped")
			return
		case <-ticker.C:
			poll()
		}
	}
}
