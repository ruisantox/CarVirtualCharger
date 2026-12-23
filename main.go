package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/enbility/spine-go/model"
)

const (
	appVersion               = "2.2.0"
	eebusActivePushInterval  = 10 * time.Second
	eebusIdlePushInterval    = 60 * time.Second
)

type ServiceMeta struct {
	Name          string    `json:"name"`
	Version       string    `json:"version"`
	StartedAt     time.Time `json:"started_at"`
	UptimeSeconds int64     `json:"uptime_seconds"`
}

type ModuleStatus struct {
	Enabled    bool   `json:"enabled"`
	Configured bool   `json:"configured"`
	Status     string `json:"status"`
	Detail     string `json:"detail"`
}

type ModulesStatus struct {
	Phase1EEBUS  ModuleStatus `json:"phase1_eebus"`
	Phase2Volvo  ModuleStatus `json:"phase2_volvo"`
	Phase3Shelly ModuleStatus `json:"phase3_shelly"`
}

type EEBUSStatus struct {
	DeviceName         string              `json:"device_name"`
	MDNSServiceName    string              `json:"mdns_service_name"`
	Brand              string              `json:"brand"`
	Model              string              `json:"model"`
	Serial             string              `json:"serial"`
	DeviceType         string              `json:"device_type"`
	SKI                string              `json:"ski"`
	SKIFormatted       string              `json:"ski_formatted"`
	ShipID             string              `json:"ship_id"`
	Port               int                 `json:"port"`
	AutoAccept         bool                `json:"auto_accept"`
	ActivePhases       []string            `json:"active_phases"`
	PairingState       string              `json:"pairing_state"`
	PairingLabel       string              `json:"pairing_label"`
	UseCases           []string            `json:"use_cases"`
	ConnectedPeers     []PeerInfo          `json:"connected_peers"`
	PendingPeers       []PeerInfo          `json:"pending_peers"`
	DiscoveredServices []DiscoveredService `json:"discovered_services"`
}

type BridgeTelemetry struct {
	Mode                    string                                  `json:"mode"`
	OperatingState          model.DeviceDiagnosisOperatingStateType `json:"operating_state"`
	OperatingLabel          string                                  `json:"operating_label"`
	PowerW                  float64                                 `json:"power_w"`
	PowerSource             string                                  `json:"power_source,omitempty"`
	CarProvider             string                                  `json:"car_provider,omitempty"`
	PhasePowersW            map[string]float64                      `json:"phase_powers_w"`
	PhaseCurrentsA          map[string]float64                      `json:"phase_currents_a"`
	PhaseVoltagesV          map[string]float64                      `json:"phase_voltages_v"`
	TotalEnergyWh           float64                                 `json:"total_energy_wh"`
	SessionEnergyWh         float64                                 `json:"session_energy_wh"`
	CarConnected            bool                                    `json:"car_connected"`
	CarCharging             bool                                    `json:"car_charging"`
	HomeChargingActive      bool                                    `json:"home_charging_active"`
	ManualHomeCharge        bool                                    `json:"manual_home_charge"`
	VictronControlEnabled   bool                                    `json:"victron_control_enabled"`
	PublicChargerIgnored    bool                                    `json:"public_charger_ignored"`
	SocPercent              *float64                                `json:"soc_percent"`
	TargetSocPercent        *int                                    `json:"target_soc_percent"`
	EstimatedChargeMinutes  *int                                    `json:"estimated_charge_minutes"`
	ChargingCurrentLimitA   *int                                    `json:"charging_current_limit_a"`
	CarPowerW               *float64                                `json:"car_power_w"`
	ElectricRangeKm         *int                                    `json:"electric_range_km"`
	ChargingType            string                                  `json:"charging_type"`
	ChargerConnectionStatus string                                  `json:"charger_connection_status"`
	ChargingStatus          string                                  `json:"charging_status"`
	ActiveSessionID         string                                  `json:"active_session_id"`
	ActiveSessionSeconds    int64                                   `json:"active_session_seconds"`
	LastVictronLimitW       *float64                                `json:"last_victron_limit_w"`
	LastVictronLimitA       *float64                                `json:"last_victron_limit_a"`
	LastVictronCommandAt    *time.Time                              `json:"last_victron_command_at"`
	LastVictronCommandNote  string                                  `json:"last_victron_command_note"`
	LastVolvoPollAt         *time.Time                              `json:"last_volvo_poll_at"`
	LastVolvoError          string                                  `json:"last_volvo_error"`
	CarPollMode             string                                  `json:"car_poll_mode"`
	LastShellyPollAt        *time.Time                              `json:"last_shelly_poll_at"`
	LastShellyError         string                                  `json:"last_shelly_error"`
}

type StatusSnapshot struct {
	Service   ServiceMeta     `json:"service"`
	Modules   ModulesStatus   `json:"modules"`
	EEBUS     EEBUSStatus     `json:"eebus"`
	Telemetry BridgeTelemetry `json:"telemetry"`
}

type AppState struct {
	mu        sync.RWMutex
	cfg       Config
	startedAt time.Time

	modules ModulesStatus
	eebus   EEBUSStatus

	volvoActive  bool
	shellyActive bool

	volvoState  VolvoState
	shellyState ShellyState

	hasSessionStart       bool
	sessionStartWh        float64
	wasHomeCharging       bool
	manualHomeCharge      bool
	victronControlEnabled bool
	activePhases          []string

	lastVictronLimitW      *float64
	lastVictronLimitA      *float64
	lastVictronCommandAt   *time.Time
	lastVictronCommandNote string

	sessionStore   *SessionStore
	powerEstimator PowerEstimator
	carProviderID  string
	nowFn          func() time.Time
	telemetry      BridgeTelemetry
}

func NewAppState(cfg Config) *AppState {
	now := time.Now().UTC()
	deviceName := cfg.EEBUSDeviceName
	if deviceName == "" {
		deviceName = cfg.EEBUSModel
	}
	carProviderID := ""
	switch {
	case cfg.EnableVolvo:
		carProviderID = "volvo"
	case cfg.EnableTesla:
		carProviderID = "tesla"
	}
	st := &AppState{
		cfg:       cfg,
		startedAt: now,
		modules: ModulesStatus{
			Phase1EEBUS: ModuleStatus{
				Enabled:    true,
				Configured: true,
				Status:     "starting",
				Detail:     "Initializing EEBUS virtual EVSE",
			},
			Phase2Volvo: ModuleStatus{
				Enabled: cfg.EnableVolvo || cfg.EnableTesla,
				Status:  "disabled",
				Detail:  "Car API disabled",
			},
			Phase3Shelly: ModuleStatus{
				Enabled: cfg.EnableShelly,
				Status:  "disabled",
				Detail:  "ENABLE_SHELLY=false",
			},
		},
		eebus: EEBUSStatus{
			DeviceName:      deviceName,
			MDNSServiceName: deviceName,
			Brand:           cfg.EEBUSBrand,
			Model:           cfg.EEBUSModel,
			Serial:          cfg.EEBUSSerial,
			DeviceType:      string(model.DeviceTypeTypeChargingStation),
			Port:            cfg.EEBUSPort,
			AutoAccept:      cfg.EEBUSAutoAccept,
			ActivePhases:    resolveActivePhases(nil, cfg.ShellySinglePhase, cfg.EEBUSMaxPowerW),
			PairingState:    "waiting",
			PairingLabel:    "Waiting for Pairing",
			UseCases:        []string{"EVSECC", "EVCC", "EVCEM", "EVSOC", "MPC"},
		},
		victronControlEnabled: false,
		powerEstimator:        DefaultPowerEstimator{},
		carProviderID:         carProviderID,
		nowFn:                 func() time.Time { return time.Now().UTC() },
	}
	st.activePhases = append([]string(nil), st.eebus.ActivePhases...)
	st.recomputeLocked()
	return st
}

func (s *AppState) SetPhase1Status(status, detail string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.modules.Phase1EEBUS.Status = status
	s.modules.Phase1EEBUS.Detail = detail
}

func (s *AppState) SetPhase2Status(enabled, configured bool, status, detail string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.modules.Phase2Volvo = ModuleStatus{
		Enabled:    enabled,
		Configured: configured,
		Status:     status,
		Detail:     detail,
	}
	s.volvoActive = enabled && configured && status == "running"
	s.recomputeLocked()
}

func (s *AppState) SetPhase3Status(enabled, configured bool, status, detail string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.modules.Phase3Shelly = ModuleStatus{
		Enabled:    enabled,
		Configured: configured,
		Status:     status,
		Detail:     detail,
	}
	s.shellyActive = enabled && configured && status == "running"
	s.recomputeLocked()
}

func (s *AppState) SetEEBUSIdentity(ski, shipID, mdnsServiceName string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.eebus.SKI = ski
	s.eebus.SKIFormatted = FormatSKI(ski)
	s.eebus.ShipID = shipID
	if mdnsServiceName != "" {
		s.eebus.DeviceName = mdnsServiceName
		s.eebus.MDNSServiceName = mdnsServiceName
	}
}

func (s *AppState) SetEEBUSPeers(pairingState, pairingLabel string, peers []PeerInfo) {
	s.SetEEBUSPeersWithPending(pairingState, pairingLabel, peers, nil)
}

func (s *AppState) SetEEBUSPeersWithPending(pairingState, pairingLabel string, peers, pending []PeerInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.eebus.PairingState = pairingState
	s.eebus.PairingLabel = pairingLabel
	s.eebus.ConnectedPeers = peers
	s.eebus.PendingPeers = pending
}

func (s *AppState) SetDiscoveredServices(services []DiscoveredService) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.eebus.DiscoveredServices = services
}

func (s *AppState) SetCarProvider(providerID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.carProviderID = providerID
	s.recomputeLocked()
}

func (s *AppState) activeProviderLabelLocked() string {
	switch s.carProviderID {
	case "tesla":
		return "Tesla"
	case "volvo":
		return "Volvo"
	default:
		return "Car"
	}
}

func (s *AppState) UpdateCar(providerName string, st CarState) BridgeTelemetry {
	s.mu.Lock()
	defer s.mu.Unlock()

	if st.Available {
		s.volvoState = st
		s.modules.Phase2Volvo.Status = "running"
		switch providerName {
		case "Tesla":
			s.modules.Phase2Volvo.Detail = "Polling Tesla Fleet API"
		case "Volvo":
			s.modules.Phase2Volvo.Detail = "Polling Volvo Energy API v2"
		default:
			s.modules.Phase2Volvo.Detail = "Polling Car API"
		}
	} else {
		// Preserve last known vehicle values on transient API failure (staleness
		// check in FuseTelemetry expires them after sustained outages).
		s.volvoState.LastPollAt = st.LastPollAt
		s.volvoState.LastError = st.LastError
		s.volvoState.PollMode = st.PollMode
		if s.modules.Phase2Volvo.Status == "running" || s.modules.Phase2Volvo.Status == "starting" {
			s.modules.Phase2Volvo.Status = "degraded"
			s.modules.Phase2Volvo.Detail = st.LastError
		}
	}

	return s.recomputeLocked()
}

func (s *AppState) UpdateVolvo(st VolvoState) BridgeTelemetry {
	s.mu.Lock()
	label := s.activeProviderLabelLocked()
	s.mu.Unlock()
	return s.UpdateCar(label, st)
}

func (s *AppState) UpdateShelly(st ShellyState) BridgeTelemetry {
	s.mu.Lock()
	defer s.mu.Unlock()

	if st.Available {
		s.shellyState = st
		s.modules.Phase3Shelly.Status = "running"
		s.modules.Phase3Shelly.Detail = "Polling Shelly Pro 3EM RPC"
	} else {
		// Clear live power on meter failure, preserve energy counter & error metadata
		s.shellyState.Available = false
		s.shellyState.PowerW = 0
		s.shellyState.PhasePowersW = map[string]float64{"a": 0, "b": 0, "c": 0}
		s.shellyState.PhaseCurrentsA = map[string]float64{"a": 0, "b": 0, "c": 0}
		s.shellyState.LastPollAt = st.LastPollAt
		s.shellyState.LastError = st.LastError
		if s.modules.Phase3Shelly.Status == "running" || s.modules.Phase3Shelly.Status == "starting" {
			s.modules.Phase3Shelly.Status = "degraded"
			s.modules.Phase3Shelly.Detail = st.LastError
		}
	}

	return s.recomputeLocked()
}

func (s *AppState) SetSessionStore(store *SessionStore) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sessionStore = store
}

func (s *AppState) ApplyControlState(st ControlState) BridgeTelemetry {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.victronControlEnabled = st.VictronControlEnabled
	s.manualHomeCharge = st.ManualHomeCharge
	resolved := resolveActivePhases(st.ActivePhases, s.cfg.ShellySinglePhase, s.cfg.EEBUSMaxPowerW)
	s.activePhases = append([]string(nil), resolved...)
	s.eebus.ActivePhases = append([]string(nil), resolved...)
	return s.recomputeLocked()
}

func (s *AppState) ControlState() ControlState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var phases []string
	if len(s.activePhases) > 0 {
		phases = make([]string, len(s.activePhases))
		copy(phases, s.activePhases)
	}
	return ControlState{
		VictronControlEnabled: s.victronControlEnabled,
		ManualHomeCharge:      s.manualHomeCharge,
		ActivePhases:          phases,
	}
}

func (s *AppState) SetActivePhases(raw []string) (BridgeTelemetry, []string, error) {
	normalized, err := normalizeActivePhases(raw)
	if err != nil {
		return BridgeTelemetry{}, nil, err
	}
	if len(normalized) == 0 {
		return BridgeTelemetry{}, nil, fmt.Errorf("at least one phase (L1, L2, or L3) must be selected")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.activePhases = append([]string(nil), normalized...)
	s.eebus.ActivePhases = append([]string(nil), normalized...)
	return s.recomputeLocked(), append([]string(nil), normalized...), nil
}

func (s *AppState) IsVictronControlEnabled() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.victronControlEnabled
}

func (s *AppState) SetManualHomeCharge(active bool) BridgeTelemetry {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.manualHomeCharge = active
	return s.recomputeLocked()
}

func (s *AppState) SetVictronControlEnabled(enabled bool) BridgeTelemetry {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.victronControlEnabled = enabled
	if !enabled {
		s.lastVictronCommandNote = "Victron ESS control disabled (external controller active)"
	}
	return s.recomputeLocked()
}

func (s *AppState) RecordVictronCommand(limitW, limitA *float64, note string) BridgeTelemetry {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	s.lastVictronCommandAt = &now
	s.lastVictronCommandNote = note
	if limitW != nil {
		v := *limitW
		s.lastVictronLimitW = &v
	} else {
		s.lastVictronLimitW = nil
	}
	if limitA != nil {
		v := *limitA
		s.lastVictronLimitA = &v
	} else {
		s.lastVictronLimitA = nil
	}
	return s.recomputeLocked()
}

func (s *AppState) CurrentTelemetry() BridgeTelemetry {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneTelemetry(s.telemetry)
}

func (s *AppState) Recompute() BridgeTelemetry {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recomputeLocked()
}

func (s *AppState) Snapshot() StatusSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()

	peers := make([]PeerInfo, len(s.eebus.ConnectedPeers))
	copy(peers, s.eebus.ConnectedPeers)

	pending := make([]PeerInfo, len(s.eebus.PendingPeers))
	copy(pending, s.eebus.PendingPeers)

	services := make([]DiscoveredService, len(s.eebus.DiscoveredServices))
	copy(services, s.eebus.DiscoveredServices)

	useCases := make([]string, len(s.eebus.UseCases))
	copy(useCases, s.eebus.UseCases)

	activePhases := make([]string, len(s.eebus.ActivePhases))
	copy(activePhases, s.eebus.ActivePhases)

	eebusCopy := s.eebus
	eebusCopy.ConnectedPeers = peers
	eebusCopy.PendingPeers = pending
	eebusCopy.DiscoveredServices = services
	eebusCopy.UseCases = useCases
	eebusCopy.ActivePhases = activePhases

	return StatusSnapshot{
		Service: ServiceMeta{
			Name:          "PowerFlowCharger",
			Version:       appVersion,
			StartedAt:     s.startedAt,
			UptimeSeconds: int64(time.Since(s.startedAt).Seconds()),
		},
		Modules:   s.modules,
		EEBUS:     eebusCopy,
		Telemetry: cloneTelemetry(s.telemetry),
	}
}

func cloneTelemetry(t BridgeTelemetry) BridgeTelemetry {
	out := t
	out.PhasePowersW = copyFloatMap(t.PhasePowersW)
	out.PhaseCurrentsA = copyFloatMap(t.PhaseCurrentsA)
	out.PhaseVoltagesV = copyFloatMap(t.PhaseVoltagesV)
	if t.SocPercent != nil {
		v := *t.SocPercent
		out.SocPercent = &v
	}
	if t.TargetSocPercent != nil {
		v := *t.TargetSocPercent
		out.TargetSocPercent = &v
	}
	if t.EstimatedChargeMinutes != nil {
		v := *t.EstimatedChargeMinutes
		out.EstimatedChargeMinutes = &v
	}
	if t.ChargingCurrentLimitA != nil {
		v := *t.ChargingCurrentLimitA
		out.ChargingCurrentLimitA = &v
	}
	if t.CarPowerW != nil {
		v := *t.CarPowerW
		out.CarPowerW = &v
	}
	if t.ElectricRangeKm != nil {
		v := *t.ElectricRangeKm
		out.ElectricRangeKm = &v
	}
	if t.LastVictronLimitW != nil {
		v := *t.LastVictronLimitW
		out.LastVictronLimitW = &v
	}
	if t.LastVictronLimitA != nil {
		v := *t.LastVictronLimitA
		out.LastVictronLimitA = &v
	}
	if t.LastVictronCommandAt != nil {
		v := *t.LastVictronCommandAt
		out.LastVictronCommandAt = &v
	}
	return out
}

func copyFloatMap(src map[string]float64) map[string]float64 {
	dst := map[string]float64{"a": 0, "b": 0, "c": 0}
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

func (s *AppState) recomputeLocked() BridgeTelemetry {
	carEnabled := (s.cfg.EnableVolvo || s.cfg.EnableTesla) && s.modules.Phase2Volvo.Enabled && s.modules.Phase2Volvo.Configured
	shellyEnabled := s.cfg.EnableShelly && s.modules.Phase3Shelly.Configured

	activePoll := s.cfg.VolvoPollInterval
	idlePoll := defaultVolvoIdlePollInterval
	if s.carProviderID == "tesla" {
		activePoll = s.cfg.TeslaPollInterval
		idlePoll = defaultTeslaIdlePollInterval
	}

	now := time.Now().UTC()
	if s.nowFn != nil {
		now = s.nowFn().UTC()
	}

	out := FuseTelemetry(FusionInput{
		Now:                    now,
		CarEnabled:             carEnabled,
		CarProviderID:          s.carProviderID,
		CarActivePollInterval:  activePoll,
		CarIdlePollInterval:    idlePoll,
		CarState:               s.volvoState,
		ShellyEnabled:          shellyEnabled,
		ShellySinglePhase:      s.cfg.ShellySinglePhase,
		ActivePhases:           s.activePhases,
		ShellyActiveThreshold:  s.cfg.ShellyActiveThreshold,
		ShellyState:            s.shellyState,
		MinPowerW:              s.cfg.EEBUSMinPowerW,
		MaxPowerW:              s.cfg.EEBUSMaxPowerW,
		ManualHomeCharge:       s.manualHomeCharge,
		VictronControlEnabled:  s.victronControlEnabled,
		LastVictronLimitW:      s.lastVictronLimitW,
		LastVictronLimitA:      s.lastVictronLimitA,
		LastVictronCommandAt:   s.lastVictronCommandAt,
		LastVictronCommandNote: s.lastVictronCommandNote,
		HasSessionStart:        s.hasSessionStart,
		SessionStartWh:         s.sessionStartWh,
		WasHomeCharging:        s.wasHomeCharging,
	}, s.powerEstimator)

	t := out.Telemetry
	s.hasSessionStart = out.HasSessionStart
	s.sessionStartWh = out.SessionStartWh
	if s.sessionStore != nil {
		sessID, sessSec, sessWh := s.sessionStore.Update(t, now)
		t.ActiveSessionID = sessID
		t.ActiveSessionSeconds = sessSec
		if t.SessionEnergyWh == 0 && sessWh > 0 {
			t.SessionEnergyWh = sessWh
		}
		if !shellyEnabled && t.TotalEnergyWh == 0 {
			t.TotalEnergyWh = s.sessionStore.TotalHomeEnergyWh()
		}
	}
	s.wasHomeCharging = out.WasHomeCharging

	s.telemetry = t
	return cloneTelemetry(t)
}

func main() {
	cfg, err := LoadConfig()
	if err != nil {
		_, _ = fmt.Fprintf(os.Stderr, "Configuration error: %v\n", err)
		os.Exit(1)
	}

	logger := NewRingLogger(cfg.LogLevel)
	logger.Infof("core", "Starting PowerFlowCharger v%s (DATA_DIR=%s)", appVersion, cfg.DataDir)

	state := NewAppState(cfg)
	sessionStore := NewSessionStore(cfg.DataDir, logger)
	switch {
	case cfg.EnableTesla && !cfg.EnableVolvo:
		label := "Tesla"
		if len(cfg.TeslaVIN) >= 4 {
			label = "Tesla · " + cfg.TeslaVIN[len(cfg.TeslaVIN)-4:]
		}
		sessionStore.SetVehicleLabel(label)
	case cfg.EnableVolvo:
		if cfg.EnableTesla {
			logger.Warnf("core", "Both ENABLE_VOLVO and ENABLE_TESLA are true; using Volvo as primary Car API provider (disable one to avoid ambiguity)")
		}
		label := "Volvo"
		if len(cfg.VolvoVIN) >= 4 {
			label = "Volvo · " + cfg.VolvoVIN[len(cfg.VolvoVIN)-4:]
		}
		sessionStore.SetVehicleLabel(label)
	}
	state.SetSessionStore(sessionStore)
	savedControl := loadControlState(cfg.DataDir)
	state.ApplyControlState(savedControl)
	logger.Infof("core", "Loaded control state (victron_control=%v, manual_home_charge=%v, active_phases=%v)",
		savedControl.VictronControlEnabled, savedControl.ManualHomeCharge, savedControl.ActivePhases)

	var carController CarController = VolvoReadOnlyController{}
	if cfg.EnableTesla && !cfg.EnableVolvo {
		carController = ReadOnlyCarController{ProviderName: "Tesla Fleet API"}
	}

	bridge, err := NewEEBUSBridge(cfg, logger, state)
	if err != nil {
		logger.Errorf("eebus", "Failed to initialize EEBUS bridge: %v", err)
		os.Exit(1)
	}
	var sink TelemetrySink = bridge
	state.SetEEBUSIdentity(bridge.SKI(), bridge.ShipID(), bridge.MDNSServiceName())

	if err := bridge.Start(); err != nil {
		logger.Errorf("eebus", "Failed to start EEBUS bridge: %v", err)
		os.Exit(1)
	}
	state.SetPhase1Status("running", fmt.Sprintf("EEBUS active on port %d", cfg.EEBUSPort))

	var applyMu sync.Mutex
	pushTelemetry := func(t BridgeTelemetry) {
		applyMu.Lock()
		defer applyMu.Unlock()
		if err := sink.ApplyTelemetry(t); err != nil {
			logger.Warnf("eebus", "Failed to push telemetry to SPINE model: %v", err)
		}
	}

	webServer, err := NewWebServer(cfg, logger, state)
	if err != nil {
		logger.Errorf("web", "Failed to initialize web server: %v", err)
		bridge.Shutdown()
		os.Exit(1)
	}
	// Initialize VolvoPoller whenever client creds exist OR Volvo is enabled,
	// so the interactive OAuth2 setup helper works even before volvo_token.json exists.
	var volvoPoller *VolvoPoller
	if cfg.EnableVolvo || (cfg.VolvoClientID != "" && cfg.VolvoClientSecret != "") || (cfg.VolvoVIN != "" && cfg.VolvoAPIKey != "") {
		var vpErr error
		volvoPoller, vpErr = NewVolvoPoller(cfg, logger, nil)
		if vpErr != nil {
			logger.Errorf("volvo", "Failed to initialize Volvo poller: %v", vpErr)
		}
	}

	// Initialize TeslaPoller whenever client creds exist OR Tesla is enabled.
	var teslaPoller *TeslaPoller
	if cfg.EnableTesla || (cfg.TeslaClientID != "" && cfg.TeslaClientSecret != "") || cfg.TeslaVIN != "" {
		var tpErr error
		teslaPoller, tpErr = NewTeslaPoller(cfg, logger, nil)
		if tpErr != nil {
			logger.Errorf("tesla", "Failed to initialize Tesla poller: %v", tpErr)
		}
	}

	webServer.SetPairHandler(bridge.PairRemoteService)
	webServer.SetSessionsHandler(sessionStore.List)
	webServer.SetSessionDeleteHandler(sessionStore.Delete)
	if teslaPoller != nil {
		webServer.SetTeslaPollNowHandler(teslaPoller.TriggerPoll)
		webServer.SetTeslaTokenHandler(func(token string) error {
			if err := teslaPoller.SaveDirectAccessToken(token); err != nil {
				return err
			}
			if cfg.EnableTesla && cfg.TeslaVIN != "" {
				state.SetPhase2Status(true, true, "starting", "Direct access token saved; polling Car API (Tesla)")
			}
			return nil
		})
		webServer.SetTeslaTokenClearHandler(func() error {
			if err := teslaPoller.ClearTokens(); err != nil {
				return err
			}
			if cfg.EnableTesla && cfg.TeslaVIN != "" {
				state.SetPhase2Status(true, false, "unconfigured", "Disconnected — complete OAuth2 login in the Web UI")
			}
			return nil
		})
		webServer.SetTeslaOAuthHandlers(
			teslaPoller.OAuthStatus,
			teslaPoller.BuildOAuthAuthURL,
			func(ctx context.Context, code, redirectURI, stateNonce string) error {
				if err := teslaPoller.ExchangeOAuthCode(ctx, code, redirectURI, stateNonce); err != nil {
					return err
				}
				if cfg.EnableTesla && cfg.TeslaVIN != "" {
					state.SetPhase2Status(true, true, "starting", "OAuth2 token saved; polling Car API (Tesla)")
				}
				return nil
			},
		)
	}
	if volvoPoller != nil {
		webServer.SetVolvoPollNowHandler(volvoPoller.TriggerPoll)
		webServer.SetVolvoTokenHandler(func(token string) error {
			if err := volvoPoller.SaveDirectAccessToken(token); err != nil {
				return err
			}
			if cfg.EnableVolvo && cfg.VolvoVIN != "" && cfg.VolvoAPIKey != "" {
				state.SetPhase2Status(true, true, "starting", "Direct access token saved; polling Car API (Volvo)")
			}
			return nil
		})
		webServer.SetVolvoTokenClearHandler(func() error {
			if err := volvoPoller.ClearTokens(); err != nil {
				return err
			}
			if cfg.EnableVolvo && cfg.VolvoVIN != "" && cfg.VolvoAPIKey != "" {
				state.SetPhase2Status(true, false, "unconfigured", "Disconnected — complete OAuth2 login in the Web UI")
			}
			return nil
		})
		webServer.SetVolvoOAuthHandlers(
			volvoPoller.OAuthStatus,
			volvoPoller.BuildOAuthAuthURL,
			func(ctx context.Context, code, redirectURI, stateNonce string) error {
				if err := volvoPoller.ExchangeOAuthCode(ctx, code, redirectURI, stateNonce); err != nil {
					return err
				}
				if cfg.EnableVolvo && cfg.VolvoVIN != "" && cfg.VolvoAPIKey != "" {
					state.SetPhase2Status(true, true, "starting", "OAuth2 token saved; polling Car API (Volvo)")
				}
				return nil
			},
		)
	}
	var activeCar CarProvider
	switch {
	case cfg.EnableVolvo && volvoPoller != nil:
		activeCar = volvoPoller
	case cfg.EnableTesla && !cfg.EnableVolvo && teslaPoller != nil:
		activeCar = teslaPoller
	}
	webServer.SetChargeHandler(func(active bool) BridgeTelemetry {
		t := state.SetManualHomeCharge(active)
		if err := saveControlState(cfg.DataDir, state.ControlState()); err != nil {
			logger.Warnf("core", "Failed to save control state: %v", err)
		}
		pushTelemetry(t)
		if activeCar != nil {
			activeCar.TriggerPoll()
		}
		logger.Infof("core", "Manual home charging session set to %v", active)
		return t
	})
	webServer.SetVictronControlHandler(func(enabled bool) BridgeTelemetry {
		t := state.SetVictronControlEnabled(enabled)
		if err := saveControlState(cfg.DataDir, state.ControlState()); err != nil {
			logger.Warnf("core", "Failed to save control state: %v", err)
		}
		pushTelemetry(t)
		if activeCar != nil {
			activeCar.TriggerPoll()
		}
		logger.Infof("core", "Victron ESS control set to %v", enabled)
		return t
	})
	webServer.SetEEBUSPhasesHandler(func(phases []string) (BridgeTelemetry, []string, error) {
		t, normalized, err := state.SetActivePhases(phases)
		if err != nil {
			return BridgeTelemetry{}, nil, err
		}
		if err := saveControlState(cfg.DataDir, state.ControlState()); err != nil {
			logger.Warnf("core", "Failed to save control state: %v", err)
		}
		pushTelemetry(t)
		logger.Infof("eebus", "Active Car → EEBUS phases set to %v", normalized)
		return t, normalized, nil
	})
	bridge.SetLimitCommandHandler(func(limitW, limitA *float64, active bool) {
		if !state.IsVictronControlEnabled() {
			note := "Ignored Victron ESS command (Victron control disabled for external controller)"
			logger.Infof("eebus", "%s", note)
			t := state.RecordVictronCommand(limitW, limitA, note)
			pushTelemetry(t)
			return
		}
		note, err := carController.ApplyChargeLimit(context.Background(), limitW, limitA, active)
		if err != nil {
			note = "Failed to apply Victron command: " + err.Error()
			logger.Warnf("eebus", "%s", note)
		} else {
			logger.Infof("eebus", "%s", note)
		}
		t := state.RecordVictronCommand(limitW, limitA, note)
		pushTelemetry(t)
	})
	if err := webServer.Start(); err != nil {
		logger.Errorf("web", "Failed to start web server: %v", err)
		bridge.Shutdown()
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var wg sync.WaitGroup

	// Unified Car API poller startup (Volvo Energy API v2 or Tesla Fleet API)
	startCarPoller := func(car CarProvider, ok bool, reason string, canWaitForUI bool) {
		mod := car.ProviderID()
		label := car.DisplayName()
		if !ok && canWaitForUI {
			logger.Infof(mod, "Car %s waiting for Test Access Token or OAuth2 login in Web UI", label)
			state.SetPhase2Status(true, true, "unconfigured", "Paste a Test Access Token or complete OAuth2 login in the Web UI")
		} else if !ok {
			logger.Warnf(mod, "Car %s enabled but unconfigured (%s); degrading gracefully", label, reason)
			state.SetPhase2Status(true, false, "unconfigured", reason)
			return
		} else {
			state.SetPhase2Status(true, true, "starting", fmt.Sprintf("Starting %s poller", label))
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			car.RunAdaptive(ctx, func() bool {
				t := state.CurrentTelemetry()
				return t.HomeChargingActive || t.ManualHomeCharge
			}, func(st CarState) {
				t := state.UpdateCar(label, st)
				pushTelemetry(t)
			})
		}()
	}

	switch {
	case !cfg.EnableVolvo && !cfg.EnableTesla:
		logger.Infof("volvo", "Car API module disabled (ENABLE_VOLVO=false, ENABLE_TESLA=false)")
		state.SetPhase2Status(false, false, "disabled", "disabled (ENABLE_VOLVO=false)")
	case activeCar == nil:
		if cfg.EnableVolvo {
			state.SetPhase2Status(true, false, "error", "Failed to initialize Volvo poller")
		} else {
			state.SetPhase2Status(true, false, "error", "Failed to initialize Tesla poller")
		}
	case cfg.EnableVolvo:
		ok, reason := cfg.VolvoConfigured()
		startCarPoller(activeCar, ok, reason, cfg.VolvoVIN != "" && cfg.VolvoAPIKey != "")
	default:
		ok, reason := cfg.TeslaConfigured()
		startCarPoller(activeCar, ok, reason, cfg.TeslaVIN != "")
	}

	// Legacy/optional power meter poller (hidden from UI & docs)
	if shellyOK, shellyReason := cfg.ShellyConfigured(); !cfg.EnableShelly {
		logger.Debugf("shelly", "Optional meter module disabled")
		state.SetPhase3Status(false, false, "disabled", shellyReason)
	} else if !shellyOK {
		logger.Warnf("shelly", "Phase 3 Shelly module enabled but unconfigured (%s); degrading gracefully", shellyReason)
		state.SetPhase3Status(true, false, "unconfigured", shellyReason)
	} else {
		var shellyPoller PowerMeter = NewShellyPoller(cfg, logger, nil)
		state.SetPhase3Status(true, true, "starting", "Starting Shelly poller")
		wg.Add(1)
		go func() {
			defer wg.Done()
			shellyPoller.Run(ctx, func(st ShellyState) {
				t := state.UpdateShelly(st)
				pushTelemetry(t)
			})
		}()
	}

	// Push initial state immediately (Standby / 0W)
	pushTelemetry(state.CurrentTelemetry())

	// Detached periodic EEBUS publisher (10s active / 60s idle) so SPINE timestamps
	// and integrated session/total energy stay fresh independently of Car API polling.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			t := state.CurrentTelemetry()
			interval := eebusIdlePushInterval
			if t.HomeChargingActive || t.ManualHomeCharge || t.CarCharging {
				interval = eebusActivePushInterval
			}
			timer := time.NewTimer(interval)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				pushTelemetry(state.Recompute())
			}
		}
	}()

	<-ctx.Done()
	logger.Infof("core", "Shutdown signal received; stopping services cleanly")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := webServer.Shutdown(shutdownCtx); err != nil {
		logger.Warnf("web", "Web server shutdown error: %v", err)
	}

	wg.Wait()
	bridge.Shutdown()
	logger.Infof("core", "PowerFlowCharger exited cleanly")
}
