package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/enbility/eebus-go/features/server"
	shipapi "github.com/enbility/ship-go/api"
	"github.com/enbility/spine-go/model"
)

func getFreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("allocate free port: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func testBaseConfig(t *testing.T) Config {
	t.Helper()
	webPort := getFreePort(t)
	eebusPort := getFreePort(t)
	for eebusPort == webPort {
		eebusPort = getFreePort(t)
	}
	return Config{
		DataDir:               t.TempDir(),
		LogLevel:              LevelDebug,
		WebPort:               webPort,
		EEBUSPort:             eebusPort,
		EEBUSDeviceName:       "PowerFlowCharger",
		EEBUSVendorCode:       "NotBurros",
		EEBUSBrand:            "PowerFlow",
		EEBUSModel:            "DataEVChargerV1",
		EEBUSSerial:           "PFC-TEST-01",
		EEBUSCountry:          "NL",
		EEBUSAutoAccept:       true,
		EEBUSMDNSProvider:     "zeroconf",
		EEBUSMinPowerW:        4140,
		EEBUSMaxPowerW:        11000,
		VolvoTokenURL:         defaultVolvoTokenURL,
		VolvoAPIBaseURL:       defaultVolvoAPIBaseURL,
		VolvoPollInterval:     60 * time.Second,
		ShellyActiveThreshold: 50.0,
		ShellyPollInterval:    10 * time.Second,
	}
}

func TestEEBUSCertificatePersistence(t *testing.T) {
	dir := t.TempDir()
	logger := NewRingLogger(LevelInfo)
	logger.SetOutput(io.Discard)

	cert1, ski1, err := loadOrCreateEEBUSCertificate(dir, "PowerFlowCharger", "PowerFlow", "NL", "Test-01", logger)
	if err != nil {
		t.Fatalf("initial cert generation failed: %v", err)
	}
	if len(ski1) != 40 {
		t.Fatalf("expected 40-char SKI, got %q (len=%d)", ski1, len(ski1))
	}
	if len(cert1.Certificate) == 0 {
		t.Fatalf("expected non-empty certificate chain")
	}

	keyInfo, err := os.Stat(filepath.Join(dir, eebusKeyFilename))
	if err != nil {
		t.Fatalf("expected key file to exist: %v", err)
	}
	if keyInfo.Mode().Perm() != 0o600 {
		t.Fatalf("expected key file perm 0600, got %o", keyInfo.Mode().Perm())
	}

	_, ski2, err := loadOrCreateEEBUSCertificate(dir, "PowerFlowCharger", "PowerFlow", "NL", "Test-01", logger)
	if err != nil {
		t.Fatalf("reload persisted cert failed: %v", err)
	}
	if ski1 != ski2 {
		t.Fatalf("SKI changed across restart: %s != %s", ski1, ski2)
	}
}

func TestEEBUSBridgeSetupAndTelemetry(t *testing.T) {
	cfg := testBaseConfig(t)
	logger := NewRingLogger(LevelInfo)
	logger.SetOutput(io.Discard)
	state := NewAppState(cfg)

	bridge, err := NewEEBUSBridge(cfg, logger, state)
	if err != nil {
		t.Fatalf("NewEEBUSBridge failed: %v", err)
	}

	if len(bridge.SKI()) != 40 {
		t.Fatalf("invalid bridge SKI: %q", bridge.SKI())
	}
	if bridge.MDNSServiceName() != "PowerFlowCharger" {
		t.Fatalf("expected MDNSServiceName PowerFlowCharger, got %q", bridge.MDNSServiceName())
	}
	if !bridge.AllowWaitingForTrust(shipapi.NewServiceIdentity(bridge.SKI(), "", "remote-gx")) {
		t.Fatalf("expected AllowWaitingForTrust to return true when auto-accept is enabled")
	}

	// With auto-accept disabled, unknown peers must wait for UI approval.
	manualCfg := testBaseConfig(t)
	manualCfg.EEBUSAutoAccept = false
	manualState := NewAppState(manualCfg)
	manualBridge, err := NewEEBUSBridge(manualCfg, logger, manualState)
	if err != nil {
		t.Fatalf("NewEEBUSBridge (manual) failed: %v", err)
	}
	if manualBridge.AllowWaitingForTrust(shipapi.NewServiceIdentity("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "", "untrusted-peer")) {
		t.Fatalf("expected AllowWaitingForTrust to return false when auto-accept is disabled")
	}
	if len(manualState.Snapshot().EEBUS.PendingPeers) != 1 {
		t.Fatalf("expected 1 pending peer awaiting approval, got %+v", manualState.Snapshot().EEBUS.PendingPeers)
	}

	localDev := bridge.svc.LocalDevice()
	evseEntity := localDev.EntityForType(model.EntityTypeTypeEVSE)
	if evseEntity == nil {
		t.Fatalf("expected EVSE entity on local SPINE device")
	}
	dcFeature := evseEntity.FeatureOfTypeAndRole(model.FeatureTypeTypeDeviceClassification, model.RoleTypeServer)
	if dcFeature == nil {
		t.Fatalf("expected DeviceClassification server feature on EVSE")
	}
	dcData, ok := dcFeature.DataCopy(model.FunctionTypeDeviceClassificationManufacturerData).(*model.DeviceClassificationManufacturerDataType)
	if !ok || dcData == nil || dcData.DeviceName == nil || string(*dcData.DeviceName) != "PowerFlowCharger" {
		t.Fatalf("unexpected EVSE DeviceClassification DeviceName: %+v", dcData)
	}
	if !evseEntity.HasUseCaseSupport(model.UseCaseFilterType{
		Actor:       model.UseCaseActorTypeEVSE,
		UseCaseName: model.UseCaseNameTypeEVSECommissioningAndConfiguration,
	}) {
		t.Fatalf("EVSE missing EVSECC use case support")
	}
	if !evseEntity.HasUseCaseSupport(model.UseCaseFilterType{
		Actor:       model.UseCaseActorTypeMonitoredUnit,
		UseCaseName: model.UseCaseNameTypeMonitoringOfPowerConsumption,
	}) {
		t.Fatalf("EVSE missing MPC use case support")
	}

	evEntity := localDev.EntityForType(model.EntityTypeTypeEV)
	if evEntity == nil {
		t.Fatalf("expected EV entity on local SPINE device")
	}
	for _, ucName := range []model.UseCaseNameType{
		model.UseCaseNameTypeEVCommissioningAndConfiguration,
		model.UseCaseNameTypeMeasurementOfElectricityDuringEVCharging,
		model.UseCaseNameTypeEVStateOfCharge,
	} {
		if !evEntity.HasUseCaseSupport(model.UseCaseFilterType{
			Actor:       model.UseCaseActorTypeEV,
			UseCaseName: ucName,
		}) {
			t.Fatalf("EV missing use case %s", ucName)
		}
	}

	soc := 76.5
	telemetry := BridgeTelemetry{
		OperatingState:  model.DeviceDiagnosisOperatingStateTypeNormalOperation,
		PowerW:          7360,
		TotalEnergyWh:   42150,
		SessionEnergyWh: 1850,
		PhasePowersW:    map[string]float64{"a": 2450, "b": 2455, "c": 2455},
		PhaseCurrentsA:  map[string]float64{"a": 10.6, "b": 10.7, "c": 10.7},
		PhaseVoltagesV:  map[string]float64{"a": 231, "b": 230, "c": 229},
		SocPercent:      &soc,
	}
	if err := bridge.ApplyTelemetry(telemetry); err != nil {
		t.Fatalf("ApplyTelemetry failed: %v", err)
	}

	p, err := bridge.ucMPC.Power()
	if err != nil || p != 7360 {
		t.Fatalf("unexpected MPC Power: val=%v err=%v", p, err)
	}
	e, err := bridge.ucMPC.EnergyConsumed()
	if err != nil || e != 42150 {
		t.Fatalf("unexpected MPC EnergyConsumed: val=%v err=%v", e, err)
	}

	evDiag, err := server.NewDeviceDiagnosis(evEntity)
	if err != nil {
		t.Fatalf("EV DeviceDiagnosis server failed: %v", err)
	}
	diagData, err := evDiag.GetState()
	if err != nil || diagData.OperatingState == nil || *diagData.OperatingState != model.DeviceDiagnosisOperatingStateTypeNormalOperation {
		t.Fatalf("unexpected EV OperatingState: %+v err=%v", diagData, err)
	}
}

func TestVolvoTokenRotationAndEnergyState(t *testing.T) {
	var tokenCalls atomic.Int32
	var stateCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/token":
			user, pass, ok := r.BasicAuth()
			if !ok || user != "test-client" || pass != "test-secret" {
				http.Error(w, "bad client auth", http.StatusUnauthorized)
				return
			}
			if err := r.ParseForm(); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if r.Form.Get("grant_type") != "refresh_token" {
				http.Error(w, "unexpected grant_type", http.StatusBadRequest)
				return
			}
			n := tokenCalls.Add(1)
			rt := r.Form.Get("refresh_token")
			w.Header().Set("Content-Type", "application/json")
			if n == 1 {
				if rt != "refresh-init" {
					http.Error(w, "expected refresh-init", http.StatusBadRequest)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"access_token":  "access-rotated-1",
					"refresh_token": "refresh-rotated-2",
					"token_type":    "Bearer",
					"expires_in":    3600,
				})
				return
			}
			if rt != "refresh-rotated-2" {
				http.Error(w, "expected refresh-rotated-2", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token":  "access-rotated-2",
				"refresh_token": "refresh-rotated-3",
				"token_type":    "Bearer",
				"expires_in":    3600,
			})

		case r.Method == http.MethodGet && r.URL.Path == "/energy/v2/vehicles/YV1TESTVIN0000001/state":
			if r.Header.Get("vcc-api-key") != "my-vcc-key" {
				http.Error(w, "missing vcc-api-key", http.StatusForbidden)
				return
			}
			n := stateCalls.Add(1)
			auth := r.Header.Get("Authorization")
			if n == 1 && auth == "Bearer access-rotated-1" {
				// Simulate expired token on first try to verify 401 -> refresh -> retry
				http.Error(w, "expired", http.StatusUnauthorized)
				return
			}
			if auth != "Bearer access-rotated-2" {
				http.Error(w, "unexpected bearer token: "+auth, http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"chargerConnectionStatus": {"status": "OK", "value": "CONNECTED", "updatedAt": "2026-12-18T17:00:00Z"},
				"chargingSystemStatus": {"status": "OK", "value": "CHARGING", "updatedAt": "2026-12-18T17:00:00Z"},
				"chargingType": {"status": "OK", "value": "AC", "updatedAt": "2026-12-18T17:00:00Z"},
				"batteryChargeLevel": {"status": "OK", "value": 78.5, "unit": "percentage", "updatedAt": "2026-12-18T17:00:00Z"},
				"electricRange": {"status": "OK", "value": 310.0, "unit": "km", "updatedAt": "2026-12-18T17:00:00Z"},
				"chargingPower": {"status": "OK", "value": 11040.0, "unit": "W", "updatedAt": "2026-12-18T17:00:00Z"},
				"targetBatteryChargeLevel": {"status": "OK", "value": 90.0, "unit": "%", "updatedAt": "2026-12-18T17:00:00Z"},
				"estimatedChargingTimeToTargetBatteryChargeLevel": {"status": "OK", "value": 45.0, "unit": "MINUTES", "updatedAt": "2026-12-18T17:00:00Z"}
			}`))

		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	cfg := testBaseConfig(t)
	cfg.EnableVolvo = true
	cfg.VolvoVIN = "YV1TESTVIN0000001"
	cfg.VolvoAPIKey = "my-vcc-key"
	cfg.VolvoClientID = "test-client"
	cfg.VolvoClientSecret = "test-secret"
	cfg.VolvoRefreshToken = "refresh-init"
	cfg.VolvoTokenURL = srv.URL + "/token"
	cfg.VolvoAPIBaseURL = srv.URL + "/energy/v2"

	logger := NewRingLogger(LevelInfo)
	logger.SetOutput(io.Discard)

	poller, err := NewVolvoPoller(cfg, logger, srv.Client())
	if err != nil {
		t.Fatalf("NewVolvoPoller failed: %v", err)
	}

	st, err := poller.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("PollOnce failed: %v", err)
	}
	if !st.Available || st.ChargerConnectionStatus != "CONNECTED" || st.ChargingStatus != "CHARGING" {
		t.Fatalf("unexpected Volvo state: %+v", st)
	}
	if st.BatteryChargeLevel == nil || *st.BatteryChargeLevel != 78.5 {
		t.Fatalf("unexpected BatteryChargeLevel: %+v", st.BatteryChargeLevel)
	}
	if st.ElectricRangeKm == nil || *st.ElectricRangeKm != 310 {
		t.Fatalf("unexpected ElectricRangeKm: %+v", st.ElectricRangeKm)
	}
	if st.ChargingPowerW == nil || *st.ChargingPowerW != 11040 {
		t.Fatalf("unexpected ChargingPowerW: %+v", st.ChargingPowerW)
	}
	if st.TargetSocPercent == nil || *st.TargetSocPercent != 90 {
		t.Fatalf("unexpected TargetSocPercent: %+v", st.TargetSocPercent)
	}
	if st.EstimatedChargeMinutes == nil || *st.EstimatedChargeMinutes != 45 {
		t.Fatalf("unexpected EstimatedChargeMinutes: %+v", st.EstimatedChargeMinutes)
	}

	rawToken, err := os.ReadFile(cfg.VolvoTokenFile())
	if err != nil {
		t.Fatalf("expected volvo_token.json to be persisted: %v", err)
	}
	var saved volvoTokenFile
	if err := json.Unmarshal(rawToken, &saved); err != nil {
		t.Fatalf("decode persisted token file: %v", err)
	}
	if saved.RefreshToken != "refresh-rotated-3" || saved.AccessToken != "access-rotated-2" {
		t.Fatalf("unexpected persisted tokens: %+v", saved)
	}

	// Verify restart loads rotated refresh token from /data/volvo_token.json
	poller2, err := NewVolvoPoller(cfg, logger, srv.Client())
	if err != nil {
		t.Fatalf("NewVolvoPoller restart failed: %v", err)
	}
	if poller2.tokens.RefreshToken != "refresh-rotated-3" {
		t.Fatalf("expected restarted poller to load refresh-rotated-3, got %q", poller2.tokens.RefreshToken)
	}
}

func TestShellyPollerThreePhaseAndSinglePhase(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rpc/Shelly.GetStatus" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"em:0": {
				"id": 0,
				"a_current": 10.5, "a_voltage": 230.2, "a_act_power": 2417.1,
				"b_current": 10.6, "b_voltage": 231.0, "b_act_power": 2448.6,
				"c_current": 10.7, "c_voltage": 229.8, "c_act_power": 2458.8,
				"total_act_power": 7324.5
			},
			"emdata:0": {
				"id": 0,
				"total_act": 123456.7
			},
			"em1:1": {
				"id": 1,
				"current": 15.3,
				"voltage": 230.1,
				"act_power": 3520.2
			},
			"em1data:1": {
				"id": 1,
				"total_act": 9876.5
			}
		}`))
	}))
	defer srv.Close()

	logger := NewRingLogger(LevelInfo)
	logger.SetOutput(io.Discard)

	// 3-phase mode
	cfg3 := testBaseConfig(t)
	cfg3.EnableShelly = true
	cfg3.ShellyIP = srv.URL
	cfg3.ShellySinglePhase = false

	p3 := NewShellyPoller(cfg3, logger, srv.Client())
	st3, err := p3.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("3-phase PollOnce failed: %v", err)
	}
	if !st3.Available || st3.PowerW != 7324.5 || st3.TotalEnergyWh != 123456.7 {
		t.Fatalf("unexpected 3-phase state: %+v", st3)
	}
	if st3.PhasePowersW["a"] != 2417.1 || st3.PhaseCurrentsA["b"] != 10.6 || st3.PhaseVoltagesV["c"] != 229.8 {
		t.Fatalf("unexpected 3-phase per-phase values: %+v", st3)
	}

	// Single-phase mode on channel 1
	cfg1 := testBaseConfig(t)
	cfg1.EnableShelly = true
	cfg1.ShellyIP = srv.URL
	cfg1.ShellySinglePhase = true
	cfg1.ShellyPhaseChannel = 1

	p1 := NewShellyPoller(cfg1, logger, srv.Client())
	st1, err := p1.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("1-phase PollOnce failed: %v", err)
	}
	if !st1.Available || st1.PowerW != 3520.2 || st1.TotalEnergyWh != 9876.5 {
		t.Fatalf("unexpected 1-phase state: %+v", st1)
	}
	if st1.PhasePowersW["a"] != 3520.2 || st1.PhaseCurrentsA["a"] != 15.3 || st1.PhaseVoltagesV["a"] != 230.1 {
		t.Fatalf("unexpected 1-phase mapped values: %+v", st1)
	}
}

func TestTelemetryFusionAndPublicChargerFiltering(t *testing.T) {
	// 1. Phase 1 test mode
	cfg := testBaseConfig(t)
	state := NewAppState(cfg)
	tel := state.CurrentTelemetry()
	if tel.Mode != "phase1_test" || tel.OperatingState != model.DeviceDiagnosisOperatingStateTypeStandby || tel.PowerW != 0 {
		t.Fatalf("unexpected Phase 1 test mode telemetry: %+v", tel)
	}

	// 2. Volvo + Shelly combined mode
	cfg.EnableVolvo = true
	cfg.EnableShelly = true
	state = NewAppState(cfg)
	state.SetPhase2Status(true, true, "running", "active")
	state.SetPhase3Status(true, true, "running", "active")

	soc := 62.0
	// Case A: Car is charging on a public DC fast charger while home Shelly shows 12.5W (<= 50W)
	state.UpdateVolvo(VolvoState{
		Available:               true,
		ChargerConnectionStatus: "CONNECTED",
		ChargingStatus:          "CHARGING",
		ChargingType:            "DC",
		BatteryChargeLevel:      &soc,
	})
	tel = state.UpdateShelly(ShellyState{
		Available:     true,
		PowerW:        12.5,
		TotalEnergyWh: 10000,
	})
	if tel.Mode != "volvo_and_shelly" || !tel.PublicChargerIgnored || tel.HomeChargingActive || tel.PowerW != 0 || tel.OperatingState != model.DeviceDiagnosisOperatingStateTypeStandby {
		t.Fatalf("expected public charger to be ignored as standby 0W, got: %+v", tel)
	}

	// Case B: Car is plugged in at home and waiting (idle)
	tel = state.UpdateVolvo(VolvoState{
		Available:               true,
		ChargerConnectionStatus: "CONNECTED",
		ChargingStatus:          "IDLE",
		ChargingType:            "AC",
		BatteryChargeLevel:      &soc,
	})
	if tel.PublicChargerIgnored || !tel.CarConnected || tel.HomeChargingActive || tel.OperatingState != model.DeviceDiagnosisOperatingStateTypeStandby {
		t.Fatalf("expected plugged idle at home, got: %+v", tel)
	}

	// Case C: Home charger ramps up above 50W -> Active home charging & session energy starts tracking
	tel = state.UpdateShelly(ShellyState{
		Available:      true,
		PowerW:         7360,
		TotalEnergyWh:  10500,
		PhasePowersW:   map[string]float64{"a": 2450, "b": 2455, "c": 2455},
		PhaseCurrentsA: map[string]float64{"a": 10.6, "b": 10.7, "c": 10.7},
		PhaseVoltagesV: map[string]float64{"a": 230, "b": 230, "c": 230},
	})
	if !tel.HomeChargingActive || tel.OperatingState != model.DeviceDiagnosisOperatingStateTypeNormalOperation || tel.PowerW != 7360 {
		t.Fatalf("expected active home charging at 7360W, got: %+v", tel)
	}
	tel = state.UpdateShelly(ShellyState{
		Available:     true,
		PowerW:        7360,
		TotalEnergyWh: 12000,
	})
	if tel.SessionEnergyWh != 1500 {
		t.Fatalf("expected session energy delta 1500Wh, got %v", tel.SessionEnergyWh)
	}

	// 3. Shelly-only mode
	cfgShelly := testBaseConfig(t)
	cfgShelly.EnableShelly = true
	stateShelly := NewAppState(cfgShelly)
	stateShelly.SetPhase3Status(true, true, "running", "active")
	tel = stateShelly.UpdateShelly(ShellyState{
		Available:     true,
		PowerW:        3600,
		TotalEnergyWh: 5000,
	})
	if tel.Mode != "shelly_only" || !tel.HomeChargingActive || tel.PowerW != 3600 {
		t.Fatalf("unexpected shelly_only telemetry: %+v", tel)
	}

	// 4. Car-only mode (no GPS): Charge/Off button marks home session;
	// external pause keeps home session armed until user presses Off.
	cfgCar := testBaseConfig(t)
	cfgCar.EnableVolvo = true
	stateCar := NewAppState(cfgCar)
	stateCar.SetPhase2Status(true, true, "running", "active")

	tel = stateCar.UpdateVolvo(VolvoState{
		Available:               true,
		ChargerConnectionStatus: "CONNECTED",
		ChargingStatus:          "CHARGING",
		ChargingType:            "AC",
		BatteryChargeLevel:      &soc,
	})
	if tel.HomeChargingActive || !tel.PublicChargerIgnored || tel.OperatingState != model.DeviceDiagnosisOperatingStateTypeStandby {
		t.Fatalf("expected charging without Charge button to stay Standby/away, got: %+v", tel)
	}
	tel = stateCar.SetManualHomeCharge(true)
	if !tel.HomeChargingActive || tel.OperatingState != model.DeviceDiagnosisOperatingStateTypeNormalOperation {
		t.Fatalf("expected Charge button + CHARGING to mark HomeChargingActive, got: %+v", tel)
	}
	tel = stateCar.UpdateVolvo(VolvoState{
		Available:               true,
		ChargerConnectionStatus: "CONNECTED",
		ChargingStatus:          "IDLE",
		ChargingType:            "AC",
		BatteryChargeLevel:      &soc,
	})
	if !tel.ManualHomeCharge || tel.HomeChargingActive || tel.OperatingState != model.DeviceDiagnosisOperatingStateTypeStandby {
		t.Fatalf("expected external pause to keep ManualHomeCharge armed in Standby, got: %+v", tel)
	}
	tel = stateCar.SetManualHomeCharge(false)
	if tel.ManualHomeCharge || tel.HomeChargingActive {
		t.Fatalf("expected Off button to clear home session, got: %+v", tel)
	}
}

func TestWebServerEndpointsAndSSE(t *testing.T) {
	cfg := testBaseConfig(t)
	logger := NewRingLogger(LevelInfo)
	logger.SetOutput(io.Discard)
	logger.Infof("core", "initial test log line")

	state := NewAppState(cfg)
	state.SetEEBUSIdentity("0123456789abcdef0123456789abcdef01234567", "PowerFlow-DataEVChargerV1-PFC-TEST-01", "PowerFlowCharger")
	state.SetPhase1Status("running", "EEBUS active")

	ws, err := NewWebServer(cfg, logger, state)
	if err != nil {
		t.Fatalf("NewWebServer failed: %v", err)
	}
	var pairedSKI, pairedName string
	ws.SetPairHandler(func(ski, name string) error {
		pairedSKI = ski
		pairedName = name
		return nil
	})
	ws.SetChargeHandler(func(active bool) BridgeTelemetry {
		return state.SetManualHomeCharge(active)
	})
	ws.SetVictronControlHandler(func(enabled bool) BridgeTelemetry {
		return state.SetVictronControlEnabled(enabled)
	})
	store := NewSessionStore(cfg.DataDir, logger)
	state.SetSessionStore(store)
	ws.SetSessionsHandler(store.List)
	var pollTriggered bool
	ws.SetVolvoPollNowHandler(func() {
		pollTriggered = true
	})
	if err := ws.Start(); err != nil {
		t.Fatalf("WebServer Start failed: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = ws.Shutdown(ctx)
	}()

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", cfg.WebPort)

	// 1. /api/health
	resp, err := http.Get(baseURL + "/api/health")
	if err != nil {
		t.Fatalf("GET /api/health failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/health status = %d", resp.StatusCode)
	}

	// 2. /api/status
	resp, err = http.Get(baseURL + "/api/status")
	if err != nil {
		t.Fatalf("GET /api/status failed: %v", err)
	}
	var snap StatusSnapshot
	if err := json.NewDecoder(resp.Body).Decode(&snap); err != nil {
		_ = resp.Body.Close()
		t.Fatalf("decode /api/status failed: %v", err)
	}
	_ = resp.Body.Close()
	if snap.EEBUS.SKI != "0123456789abcdef0123456789abcdef01234567" {
		t.Fatalf("unexpected SKI in /api/status: %q", snap.EEBUS.SKI)
	}
	if snap.EEBUS.DeviceName != "PowerFlowCharger" ||
		snap.EEBUS.MDNSServiceName != "PowerFlowCharger" ||
		snap.EEBUS.Brand != "PowerFlow" ||
		snap.EEBUS.Model != "DataEVChargerV1" ||
		snap.EEBUS.DeviceType != "ChargingStation" {
		t.Fatalf("unexpected EEBUS identity in /api/status: %+v", snap.EEBUS)
	}

	// 3. /api/logs
	resp, err = http.Get(baseURL + "/api/logs")
	if err != nil {
		t.Fatalf("GET /api/logs failed: %v", err)
	}
	var entries []LogEntry
	if err := json.NewDecoder(resp.Body).Decode(&entries); err != nil {
		_ = resp.Body.Close()
		t.Fatalf("decode /api/logs failed: %v", err)
	}
	_ = resp.Body.Close()
	if len(entries) == 0 || entries[0].Message != "initial test log line" {
		t.Fatalf("unexpected /api/logs entries: %+v", entries)
	}

	// 4. /api/logs/stream (SSE)
	sseCtx, sseCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer sseCancel()
	req, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, baseURL+"/api/logs/stream", nil)
	sseResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /api/logs/stream failed: %v", err)
	}
	defer sseResp.Body.Close()

	// Emit a live log entry after SSE subscription is open
	go func() {
		time.Sleep(100 * time.Millisecond)
		logger.Infof("shelly", "live sse test event")
	}()

	scanner := bufio.NewScanner(sseResp.Body)
	foundLive := false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, "live sse test event") {
			foundLive = true
			break
		}
	}
	if !foundLive {
		t.Fatalf("did not receive live SSE log event (err=%v)", scanner.Err())
	}

	// 5. Embedded React UI /
	resp, err = http.Get(baseURL + "/")
	if err != nil {
		t.Fatalf("GET / failed: %v", err)
	}
	htmlBytes, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(htmlBytes), "PowerFlowCharger") {
		t.Fatalf("unexpected embedded UI response: status=%d body=%s", resp.StatusCode, string(htmlBytes))
	}

	// 6. POST /api/eebus/pair
	pairResp, err := http.Post(baseURL+"/api/eebus/pair", "application/json", strings.NewReader(`{"ski":"7EF3 FD1A E627 C3EA","name":"VictronEnergy-Test"}`))
	if err != nil {
		t.Fatalf("POST /api/eebus/pair failed: %v", err)
	}
	_ = pairResp.Body.Close()
	if pairResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/eebus/pair status = %d", pairResp.StatusCode)
	}
	if pairedSKI != "7ef3fd1ae627c3ea" || pairedName != "VictronEnergy-Test" {
		t.Fatalf("unexpected pair handler args: ski=%q name=%q", pairedSKI, pairedName)
	}

	// 7. POST /api/charge
	chargeResp, err := http.Post(baseURL+"/api/charge", "application/json", strings.NewReader(`{"active":true}`))
	if err != nil {
		t.Fatalf("POST /api/charge failed: %v", err)
	}
	var chargePayload struct {
		ManualHomeCharge bool            `json:"manual_home_charge"`
		Telemetry        BridgeTelemetry `json:"telemetry"`
	}
	if err := json.NewDecoder(chargeResp.Body).Decode(&chargePayload); err != nil {
		_ = chargeResp.Body.Close()
		t.Fatalf("decode /api/charge failed: %v", err)
	}
	_ = chargeResp.Body.Close()
	if chargeResp.StatusCode != http.StatusOK || !chargePayload.ManualHomeCharge || !chargePayload.Telemetry.HomeChargingActive {
		t.Fatalf("unexpected /api/charge response: status=%d payload=%+v", chargeResp.StatusCode, chargePayload)
	}

	// 8. POST /api/control/victron (defaults to false; verify toggling true)
	ctrlResp, err := http.Post(baseURL+"/api/control/victron", "application/json", strings.NewReader(`{"enabled":true}`))
	if err != nil {
		t.Fatalf("POST /api/control/victron failed: %v", err)
	}
	var ctrlPayload struct {
		VictronControlEnabled bool            `json:"victron_control_enabled"`
		Telemetry             BridgeTelemetry `json:"telemetry"`
	}
	if err := json.NewDecoder(ctrlResp.Body).Decode(&ctrlPayload); err != nil {
		_ = ctrlResp.Body.Close()
		t.Fatalf("decode /api/control/victron failed: %v", err)
	}
	_ = ctrlResp.Body.Close()
	if ctrlResp.StatusCode != http.StatusOK || !ctrlPayload.VictronControlEnabled {
		t.Fatalf("unexpected /api/control/victron response: status=%d payload=%+v", ctrlResp.StatusCode, ctrlPayload)
	}

	// 9. GET /api/sessions
	sessResp, err := http.Get(baseURL + "/api/sessions")
	if err != nil {
		t.Fatalf("GET /api/sessions failed: %v", err)
	}
	var sessions []ChargingSession
	if err := json.NewDecoder(sessResp.Body).Decode(&sessions); err != nil {
		_ = sessResp.Body.Close()
		t.Fatalf("decode /api/sessions failed: %v", err)
	}
	_ = sessResp.Body.Close()
	if sessResp.StatusCode != http.StatusOK || len(sessions) == 0 {
		t.Fatalf("expected persisted session in GET /api/sessions: status=%d len=%d", sessResp.StatusCode, len(sessions))
	}

	// 10. POST /api/volvo/poll
	pollResp, err := http.Post(baseURL+"/api/volvo/poll", "application/json", nil)
	if err != nil {
		t.Fatalf("POST /api/volvo/poll failed: %v", err)
	}
	_ = pollResp.Body.Close()
	if pollResp.StatusCode != http.StatusOK || !pollTriggered {
		t.Fatalf("expected POST /api/volvo/poll to trigger handler: status=%d triggered=%v", pollResp.StatusCode, pollTriggered)
	}
}

func TestConfigOptionsJSONFallback(t *testing.T) {
	dir := t.TempDir()
	optionsJSON := `{
		"log_level": "DEBUG",
		"eebus_device_name": "Garage Volvo Charger",
		"enable_volvo": true,
		"volvo_vin": "yv1test1234567890",
		"volvo_model": "V60",
		"enable_shelly": true,
		"shelly_ip": "192.168.1.50",
		"shelly_single_phase": true
	}`
	if err := os.WriteFile(filepath.Join(dir, "options.json"), []byte(optionsJSON), 0o600); err != nil {
		t.Fatalf("write options.json: %v", err)
	}

	t.Setenv("DATA_DIR", dir)
	t.Setenv("SHELLY_IP", "10.0.0.99") // env var must override options.json

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig failed: %v", err)
	}
	if cfg.LogLevel != LevelDebug || !cfg.EnableVolvo || cfg.VolvoVIN != "YV1TEST1234567890" || cfg.VolvoModel != "V60" {
		t.Fatalf("unexpected config from options.json: %+v", cfg)
	}
	if cfg.EEBUSDeviceName != "Garage Volvo Charger" || cfg.EEBUSModel != "DataEVChargerV1" {
		t.Fatalf("expected EEBUSDeviceName from options.json and default EEBUSModel, got device_name=%q model=%q", cfg.EEBUSDeviceName, cfg.EEBUSModel)
	}
	if !cfg.ShellySinglePhase || cfg.ShellyIP != "10.0.0.99" {
		t.Fatalf("expected env override on SHELLY_IP and single phase from options.json: %+v", cfg)
	}
}

func TestVolvoAdaptivePollingAndOAuthHelper(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/token" {
			http.NotFound(w, r)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("code") != "auth-code-123" || r.Form.Get("code_verifier") == "" {
			http.Error(w, "unexpected grant, code, or missing PKCE verifier", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"access_token": "oauth-access-1",
			"refresh_token": "oauth-refresh-1",
			"token_type": "Bearer",
			"expires_in": 3600
		}`))
	}))
	defer srv.Close()

	cfg := testBaseConfig(t)
	cfg.EnableVolvo = true
	cfg.VolvoVIN = "YV1TESTVIN0000002"
	cfg.VolvoAPIKey = "vcc-key"
	cfg.VolvoClientID = "cid"
	cfg.VolvoClientSecret = "csec"
	cfg.VolvoTokenURL = srv.URL + "/token"
	cfg.VolvoPollInterval = 60 * time.Second

	logger := NewRingLogger(LevelInfo)
	logger.SetOutput(io.Discard)
	poller, err := NewVolvoPoller(cfg, logger, srv.Client())
	if err != nil {
		t.Fatalf("NewVolvoPoller failed: %v", err)
	}

	// Adaptive polling checks
	dIdle, modeIdle := poller.adaptiveInterval(VolvoState{Available: true, ChargerConnectionStatus: "DISCONNECTED"}, false)
	if modeIdle != "idle" || dIdle != defaultVolvoIdlePollInterval {
		t.Fatalf("expected idle/%s, got %s/%s", defaultVolvoIdlePollInterval, modeIdle, dIdle)
	}
	dActive, modeActive := poller.adaptiveInterval(VolvoState{Available: true, ChargerConnectionStatus: "CONNECTED"}, false)
	if modeActive != "active" || dActive != 60*time.Second {
		t.Fatalf("expected active/60s, got %s/%s", modeActive, dActive)
	}
	dManual, modeManual := poller.adaptiveInterval(VolvoState{}, true)
	if modeManual != "active" || dManual != 60*time.Second {
		t.Fatalf("expected active/60s during manual home charge, got %s/%s", modeManual, dManual)
	}
	dCharging, modeCharging := poller.adaptiveInterval(VolvoState{Available: true, ChargerConnectionStatus: "CONNECTED", ChargingStatus: "CHARGING"}, false)
	if modeCharging != "charging" || dCharging != 20*time.Second {
		t.Fatalf("expected charging/20s while actively charging, got %s/%s", modeCharging, dCharging)
	}

	// OAuth2 URL generation + code exchange via full pasted callback URL
	authURL, state, err := poller.BuildOAuthAuthURL("http://localhost:8099/callback")
	if err != nil {
		t.Fatalf("BuildOAuthAuthURL failed: %v", err)
	}
	if !strings.Contains(authURL, "client_id=cid") || !strings.Contains(authURL, "energy%3Astate%3Aread") || !strings.Contains(authURL, "code_challenge_method=S256") || state == "" {
		t.Fatalf("unexpected authURL=%q state=%q", authURL, state)
	}
	pasted := "http://localhost:8099/callback?code=auth-code-123&state=" + state
	if err := poller.ExchangeOAuthCode(context.Background(), pasted, "http://localhost:8099/callback", ""); err != nil {
		t.Fatalf("ExchangeOAuthCode failed: %v", err)
	}
	st := poller.OAuthStatus()
	if !st.Configured || !st.HasRefreshToken || !st.HasAccessToken {
		t.Fatalf("expected configured OAuth status after exchange, got %+v", st)
	}

	// Empty CSRF state must be rejected.
	if err := poller.ExchangeOAuthCode(context.Background(), "auth-code-no-state", "http://localhost:8099/callback", ""); err == nil {
		t.Fatalf("expected ExchangeOAuthCode to reject missing OAuth2 state")
	}

	// Direct test-token flow (strips optional Bearer prefix and works without client creds)
	cfgDirect := testBaseConfig(t)
	cfgDirect.EnableVolvo = true
	cfgDirect.VolvoVIN = "YV1TESTVIN0000003"
	cfgDirect.VolvoAPIKey = "vcc-key"
	directPoller, err := NewVolvoPoller(cfgDirect, logger, srv.Client())
	if err != nil {
		t.Fatalf("NewVolvoPoller (direct) failed: %v", err)
	}
	if err := directPoller.SaveDirectAccessToken("Bearer test-token-xyz"); err != nil {
		t.Fatalf("SaveDirectAccessToken failed: %v", err)
	}
	ds := directPoller.OAuthStatus()
	if !ds.Configured || !ds.HasAccessToken || ds.HasRefreshToken {
		t.Fatalf("expected direct-token configured status, got %+v", ds)
	}
	if err := directPoller.ClearTokens(); err != nil {
		t.Fatalf("ClearTokens failed: %v", err)
	}
	dsAfter := directPoller.OAuthStatus()
	if dsAfter.Configured || dsAfter.HasAccessToken || dsAfter.HasRefreshToken {
		t.Fatalf("expected cleared OAuth status, got %+v", dsAfter)
	}
	if _, err := os.Stat(cfgDirect.VolvoTokenFile()); !os.IsNotExist(err) {
		t.Fatalf("expected volvo_token.json to be removed, err=%v", err)
	}
}

func TestTeslaOAuthAndChargeState(t *testing.T) {
	var tokenCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/oauth2/v3/token":
			tokenCalls++
			_ = r.ParseForm()
			if r.FormValue("grant_type") == "authorization_code" && r.FormValue("code_verifier") == "" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":"missing_pkce"}`))
				return
			}
			_, _ = w.Write([]byte(`{"access_token":"tesla-access-1","refresh_token":"tesla-refresh-1","token_type":"Bearer","expires_in":3600}`))
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/vehicle_data"):
			if r.Header.Get("Authorization") != "Bearer tesla-access-1" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_, _ = w.Write([]byte(`{"response":{"charge_state":{"battery_level":74,"battery_range":186.4,"charging_state":"Charging","charge_limit_soc":80,"time_to_full_charge":1.5,"charger_power":7.4,"charge_current_request":32,"fast_charger_present":false}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	cfg := testBaseConfig(t)
	cfg.EnableTesla = true
	cfg.TeslaVIN = "5YJ3E1EA7JF000001"
	cfg.TeslaClientID = "tesla-cid"
	cfg.TeslaClientSecret = "tesla-csec"
	cfg.TeslaRegion = "eu"
	cfg.TeslaAuthURL = srv.URL + "/oauth2/v3/authorize"
	cfg.TeslaTokenURL = srv.URL + "/oauth2/v3/token"
	cfg.TeslaAPIBaseURL = srv.URL
	cfg.TeslaPollInterval = 60 * time.Second

	logger := NewRingLogger(LevelDebug)
	logger.SetOutput(io.Discard)
	poller, err := NewTeslaPoller(cfg, logger, srv.Client())
	if err != nil {
		t.Fatalf("NewTeslaPoller failed: %v", err)
	}

	authURL, state, err := poller.BuildOAuthAuthURL("https://my.home-assistant.io/redirect/oauth")
	if err != nil {
		t.Fatalf("Tesla BuildOAuthAuthURL failed: %v", err)
	}
	if !strings.Contains(authURL, "code_challenge_method=S256") || !strings.Contains(authURL, "vehicle_device_data") {
		t.Fatalf("unexpected Tesla authURL: %q", authURL)
	}

	pasted := "https://my.home-assistant.io/redirect/oauth?code=tcode-1&state=" + state
	if err := poller.ExchangeOAuthCode(context.Background(), pasted, "https://my.home-assistant.io/redirect/oauth", ""); err != nil {
		t.Fatalf("Tesla ExchangeOAuthCode failed: %v", err)
	}
	if tokenCalls != 1 {
		t.Fatalf("expected 1 token exchange call, got %d", tokenCalls)
	}

	st, err := poller.PollOnce(context.Background())
	if err != nil {
		t.Fatalf("Tesla PollOnce failed: %v", err)
	}
	if st.ChargerConnectionStatus != "CONNECTED" || st.ChargingStatus != "CHARGING" || st.ChargingType != "AC" {
		t.Fatalf("unexpected Tesla charge state: %+v", st)
	}
	if st.BatteryChargeLevel == nil || *st.BatteryChargeLevel != 74 {
		t.Fatalf("expected SoC 74, got %+v", st.BatteryChargeLevel)
	}
	if st.ChargingPowerW == nil || *st.ChargingPowerW != 7400 {
		t.Fatalf("expected ChargingPowerW 7400, got %+v", st.ChargingPowerW)
	}
	if st.ElectricRangeKm == nil || *st.ElectricRangeKm != 300 {
		t.Fatalf("expected ElectricRangeKm 300, got %+v", st.ElectricRangeKm)
	}
	if st.EstimatedChargeMinutes == nil || *st.EstimatedChargeMinutes != 90 {
		t.Fatalf("expected EstimatedChargeMinutes 90, got %+v", st.EstimatedChargeMinutes)
	}

	if err := poller.ClearTokens(); err != nil {
		t.Fatalf("Tesla ClearTokens failed: %v", err)
	}
	if _, err := os.Stat(cfg.TeslaTokenFile()); !os.IsNotExist(err) {
		t.Fatalf("expected tesla_token.json removed, err=%v", err)
	}
}

func TestSessionStoreHomeAwayAndCSV(t *testing.T) {
	dir := t.TempDir()
	logger := NewRingLogger(LevelInfo)
	logger.SetOutput(io.Discard)

	// Seed a legacy session without location/at_home to verify load() backfill.
	legacy := `[{"id":"sess-legacy","started_at":"2026-11-10T10:00:00Z","ended_at":"2026-11-10T11:00:00Z","duration_seconds":3600,"source":"manual","peak_power_w":7200,"energy_wh":7200,"active":false}]`
	if err := os.WriteFile(filepath.Join(dir, sessionsFilename), []byte(legacy), 0o600); err != nil {
		t.Fatalf("write legacy sessions.json: %v", err)
	}

	store := NewSessionStore(dir, logger)
	store.SetVehicleLabel("Volvo · 0001")

	loaded := store.List()
	if len(loaded) != 1 || !loaded[0].AtHome || loaded[0].Location != "home" || loaded[0].AvgPowerW != 7200 {
		t.Fatalf("unexpected backfilled legacy session: %+v", loaded)
	}

	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	soc1 := 40.0
	range1 := 180
	awayPower := 50000.0
	// 1. Start away/public DC session -> must NOT leak into home session return values.
	id, sec, wh := store.Update(BridgeTelemetry{
		CarCharging:          true,
		PublicChargerIgnored: true,
		HomeChargingActive:   false,
		ChargingType:         "DC",
		CarPowerW:            &awayPower,
		SocPercent:           &soc1,
		ElectricRangeKm:      &range1,
	}, t0)
	if id != "" || sec != 0 || wh != 0 {
		t.Fatalf("away session must not return active home ID/duration/Wh, got id=%q sec=%d wh=%v", id, sec, wh)
	}

	// 2. Advance away session by 30m -> ~25 kWh integrated from CarPowerW.
	soc2 := 72.0
	range2 := 300
	store.Update(BridgeTelemetry{
		CarCharging:          true,
		PublicChargerIgnored: true,
		HomeChargingActive:   false,
		ChargingType:         "DC",
		CarPowerW:            &awayPower,
		SocPercent:           &soc2,
		ElectricRangeKm:      &range2,
	}, t0.Add(30*time.Minute))

	// 3. Transition directly to home charging -> closes away session, opens home session.
	soc3 := 80.0
	range3 := 340
	homeID, _, _ := store.Update(BridgeTelemetry{
		HomeChargingActive: true,
		CarCharging:        true,
		ManualHomeCharge:   true,
		ChargingType:       "AC",
		PowerW:             11000,
		SessionEnergyWh:    0,
		SocPercent:         &soc2,
		ElectricRangeKm:    &range2,
	}, t0.Add(45*time.Minute))
	if homeID == "" {
		t.Fatalf("expected active home session ID")
	}
	store.Update(BridgeTelemetry{
		HomeChargingActive: true,
		CarCharging:        true,
		ManualHomeCharge:   true,
		ChargingType:       "AC",
		PowerW:             11000,
		SessionEnergyWh:    5500,
		SocPercent:         &soc3,
		ElectricRangeKm:    &range3,
	}, t0.Add(75*time.Minute))
	store.Update(BridgeTelemetry{HomeChargingActive: false, SocPercent: &soc3, ElectricRangeKm: &range3}, t0.Add(75*time.Minute))

	all := store.List()
	if len(all) != 3 {
		t.Fatalf("expected 3 total sessions (legacy + away + home), got %d: %+v", len(all), all)
	}
	homeOnly := FilterSessions(all, 2026, 12, "home")
	awayOnly := FilterSessions(all, 2026, 12, "away")
	if len(homeOnly) != 1 || !homeOnly[0].AtHome || homeOnly[0].EnergyWh != 5500 || homeOnly[0].Vehicle != "Volvo · 0001" {
		t.Fatalf("unexpected home session filter result: %+v", homeOnly)
	}
	if len(awayOnly) != 1 || awayOnly[0].AtHome || awayOnly[0].ChargingType != "DC" || awayOnly[0].EnergyWh < 24000 {
		t.Fatalf("unexpected away session filter result: %+v", awayOnly)
	}

	csvText := string(SessionsToCSV(all))
	if !strings.Contains(csvText, "location,at_home,vehicle") || !strings.Contains(csvText, ",away,false,Volvo · 0001,DC,") {
		t.Fatalf("CSV export missing expected columns/values: %s", csvText)
	}

	// Verify HTTP filter, CSV download, and DELETE endpoint.
	cfg := testBaseConfig(t)
	cfg.DataDir = dir
	state := NewAppState(cfg)
	ws, err := NewWebServer(cfg, logger, state)
	if err != nil {
		t.Fatalf("NewWebServer failed: %v", err)
	}
	ws.SetSessionsHandler(store.List)
	ws.SetSessionDeleteHandler(store.Delete)
	if err := ws.Start(); err != nil {
		t.Fatalf("WebServer Start failed: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = ws.Shutdown(ctx)
	}()

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", cfg.WebPort)
	resp, err := http.Get(baseURL + "/api/sessions?location=away&year=2026&month=12")
	if err != nil {
		t.Fatalf("GET /api/sessions?location=away failed: %v", err)
	}
	var apiAway []ChargingSession
	if err := json.NewDecoder(resp.Body).Decode(&apiAway); err != nil {
		_ = resp.Body.Close()
		t.Fatalf("decode away sessions failed: %v", err)
	}
	_ = resp.Body.Close()
	if len(apiAway) != 1 || apiAway[0].Location != "away" {
		t.Fatalf("expected 1 away session from API, got %+v", apiAway)
	}

	resp, err = http.Get(baseURL + "/api/sessions?format=csv&location=home")
	if err != nil {
		t.Fatalf("GET /api/sessions?format=csv failed: %v", err)
	}
	csvBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(resp.Header.Get("Content-Type"), "text/csv") || !strings.Contains(string(csvBody), ",home,true,") {
		t.Fatalf("unexpected CSV response: ct=%q body=%s", resp.Header.Get("Content-Type"), string(csvBody))
	}

	delReq, _ := http.NewRequest(http.MethodDelete, baseURL+"/api/sessions/"+apiAway[0].ID, nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE /api/sessions/{id} failed: %v", err)
	}
	_ = delResp.Body.Close()
	if delResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on session delete, got %d", delResp.StatusCode)
	}
	if len(FilterSessions(store.List(), 0, 0, "away")) != 0 {
		t.Fatalf("expected away session to be deleted")
	}
}

func TestCarModelAPIAndIdentity(t *testing.T) {
	cfg := testBaseConfig(t)
	cfg.EnableVolvo = true
	cfg.VolvoModel = "XC40"
	logger := NewRingLogger(LevelInfo)
	logger.SetOutput(io.Discard)

	state := NewAppState(cfg)
	initial := state.CurrentTelemetry()
	if initial.CarBrand != "Volvo" || initial.CarModel != "XC40" || initial.CarName != "Volvo XC40" {
		t.Fatalf("unexpected initial car identity: brand=%q model=%q name=%q", initial.CarBrand, initial.CarModel, initial.CarName)
	}

	ws, err := NewWebServer(cfg, logger, state)
	if err != nil {
		t.Fatalf("NewWebServer failed: %v", err)
	}
	ws.SetCarModelHandler(func(model string) BridgeTelemetry {
		t := state.SetCarModel(model)
		if err := saveControlState(cfg.DataDir, state.ControlState()); err != nil {
			t.OperatingLabel = err.Error()
		}
		return t
	})
	if err := ws.Start(); err != nil {
		t.Fatalf("WebServer Start failed: %v", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = ws.Shutdown(ctx)
	}()

	baseURL := fmt.Sprintf("http://127.0.0.1:%d", cfg.WebPort)
	resp, err := http.Post(baseURL+"/api/car/model", "application/json", strings.NewReader(`{"model":"  V60  "}`))
	if err != nil {
		t.Fatalf("POST /api/car/model failed: %v", err)
	}
	var payload struct {
		CarBrand  string          `json:"car_brand"`
		CarModel  string          `json:"car_model"`
		CarName   string          `json:"car_name"`
		Telemetry BridgeTelemetry `json:"telemetry"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		_ = resp.Body.Close()
		t.Fatalf("decode /api/car/model failed: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || payload.CarBrand != "Volvo" || payload.CarModel != "V60" || payload.CarName != "Volvo V60" {
		t.Fatalf("unexpected POST /api/car/model response: status=%d payload=%+v", resp.StatusCode, payload)
	}

	saved := loadControlState(cfg.DataDir)
	if saved.CarModel != "V60" {
		t.Fatalf("expected persisted control_state car_model=V60, got %q", saved.CarModel)
	}

	statusResp, err := http.Get(baseURL + "/api/status")
	if err != nil {
		t.Fatalf("GET /api/status failed: %v", err)
	}
	var snap StatusSnapshot
	if err := json.NewDecoder(statusResp.Body).Decode(&snap); err != nil {
		_ = statusResp.Body.Close()
		t.Fatalf("decode /api/status failed: %v", err)
	}
	_ = statusResp.Body.Close()
	if snap.Telemetry.CarBrand != "Volvo" || snap.Telemetry.CarModel != "V60" || snap.Telemetry.CarName != "Volvo V60" {
		t.Fatalf("unexpected car identity in /api/status: brand=%q model=%q name=%q", snap.Telemetry.CarBrand, snap.Telemetry.CarModel, snap.Telemetry.CarName)
	}
}


