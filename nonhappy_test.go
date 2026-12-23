package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/enbility/spine-go/model"
)

func newTestHandler(t *testing.T) (*WebServer, http.Handler) {
	t.Helper()
	cfg := testBaseConfig(t)
	cfg.DataDir = t.TempDir()
	ws, err := NewWebServer(cfg, NewRingLogger(LevelInfo), NewAppState(cfg))
	if err != nil {
		t.Fatalf("NewWebServer: %v", err)
	}
	return ws, ws.server.Handler
}

func doReq(h http.Handler, method, path, ctype, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if ctype != "" {
		r.Header.Set("Content-Type", ctype)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestWebNonHappyPaths(t *testing.T) {
	ws, h := newTestHandler(t)

	// Handlers not wired -> 503.
	if w := doReq(h, "POST", "/api/charge", "application/json", `{"active":true}`); w.Code != 503 {
		t.Fatalf("charge without handler: want 503 got %d", w.Code)
	}

	calls := 0
	ws.chargeFunc = func(active bool) BridgeTelemetry { calls++; return BridgeTelemetry{ManualHomeCharge: active} }
	ws.victronControlFunc = func(en bool) BridgeTelemetry { calls++; return BridgeTelemetry{VictronControlEnabled: en} }

	cases := []struct {
		name, path, ctype, body string
		want                    int
	}{
		{"invalid json", "/api/charge", "application/json", `{nope`, 400},
		{"missing field", "/api/charge", "application/json", `{}`, 400},
		{"misspelled field", "/api/charge", "application/json", `{"actve":true}`, 400},
		{"wrong type", "/api/charge", "application/json", `{"active":"yes"}`, 400},
		{"oversized body", "/api/charge", "application/json", `{"active":true,"pad":"` + strings.Repeat("x", 4096) + `"}`, 400},
		{"text/plain (CSRF)", "/api/charge", "text/plain", `{"active":true}`, 415},
		{"no content type", "/api/control/victron", "", `{"enabled":true}`, 415},
		{"victron missing field", "/api/control/victron", "application/json", `{}`, 400},
	}
	for _, c := range cases {
		if w := doReq(h, "POST", c.path, c.ctype, c.body); w.Code != c.want {
			t.Errorf("%s: want %d got %d (%s)", c.name, c.want, w.Code, w.Body.String())
		}
	}
	if calls != 0 {
		t.Fatalf("handlers must not be invoked for bad requests, calls=%d", calls)
	}
	if w := doReq(h, "POST", "/api/charge", "application/json; charset=utf-8", `{"active":false}`); w.Code != 200 || calls != 1 {
		t.Fatalf("explicit false must work: %d calls=%d", w.Code, calls)
	}
}

func TestSessionStoreRecovery(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, sessionsFilename)

	// Stale active session from a previous process is closed on load.
	start := time.Now().Add(-48 * time.Hour).UTC().Truncate(time.Second)
	raw := `[{"id":"a","started_at":"` + start.Format(time.RFC3339) + `","active":true,"duration_seconds":3600,"energy_wh":5000,"location":"home"}]`
	if err := os.WriteFile(path, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	list := NewSessionStore(dir, NewRingLogger(LevelInfo)).List()
	if len(list) != 1 || list[0].Active || list[0].EndedAt == nil || !list[0].EndedAt.Equal(start.Add(time.Hour)) {
		t.Fatalf("stale active session not closed correctly: %+v", list)
	}

	// Corrupt file is backed up rather than silently destroyed.
	dir2 := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir2, sessionsFilename), []byte("{garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := NewSessionStore(dir2, NewRingLogger(LevelInfo)).List(); len(got) != 0 {
		t.Fatalf("expected empty list, got %d", len(got))
	}
	matches, _ := filepath.Glob(filepath.Join(dir2, sessionsFilename+".corrupt-*"))
	if len(matches) != 1 {
		t.Fatalf("expected one corrupt backup, got %v", matches)
	}
}

func TestHomeSessionEnergyNotDoubleCounted(t *testing.T) {
	store := NewSessionStore(t.TempDir(), NewRingLogger(LevelInfo))
	now := time.Now()
	tel := BridgeTelemetry{HomeChargingActive: true, CarCharging: true, CarConnected: true, PowerW: 7000, SessionEnergyWh: 100}
	store.Update(tel, now)
	store.Update(tel, now.Add(time.Minute))
	store.Update(tel, now.Add(2*time.Minute))
	list := store.List()
	if len(list) == 0 || list[len(list)-1].EnergyWh != 100 {
		t.Fatalf("meter energy must be used as-is, got %+v", list)
	}
}

func TestHomeSessionStaysOpenWhilePausedWaiting(t *testing.T) {
	store := NewSessionStore(t.TempDir(), NewRingLogger(LevelInfo))
	t0 := time.Date(2026, 12, 23, 19, 0, 0, 0, time.UTC)

	// Start active home charging at 3000 W.
	id1, _, wh1 := store.Update(BridgeTelemetry{
		HomeChargingActive: true,
		ManualHomeCharge:   true,
		CarConnected:       true,
		CarCharging:        true,
		ChargingStatus:     "CHARGING",
		PowerW:             3000,
	}, t0)
	if id1 == "" || wh1 != 0 {
		t.Fatalf("expected active session with 0 Wh at start, got id=%q wh=%.1f", id1, wh1)
	}

	// Accumulate 30 min = 1500 Wh.
	id2, sec2, wh2 := store.Update(BridgeTelemetry{
		HomeChargingActive: true,
		ManualHomeCharge:   true,
		CarConnected:       true,
		CarCharging:        true,
		ChargingStatus:     "CHARGING",
		PowerW:             3000,
	}, t0.Add(30*time.Minute))
	if id2 != id1 || sec2 != 1800 || math.Abs(wh2-1500) > 0.1 {
		t.Fatalf("unexpected active update: id=%q sec=%d wh=%.1f", id2, sec2, wh2)
	}

	// Car enters PAUSED/SCHEDULED waiting at home (0 W sent to EEBUS).
	id3, sec3, wh3 := store.Update(BridgeTelemetry{
		HomeChargingActive: false,
		ManualHomeCharge:   true,
		CarConnected:       true,
		CarCharging:        false,
		ChargingStatus:     "PAUSED",
		PowerW:             0,
	}, t0.Add(45*time.Minute))
	if id3 != id1 || sec3 != 2700 || math.Abs(wh3-1500) > 0.1 {
		t.Fatalf("paused waiting should keep same session open with unchanged Wh: id=%q (want %q) sec=%d wh=%.1f", id3, id1, sec3, wh3)
	}

	// Resuming keeps same session and adds new energy only after resume.
	id4, sec4, wh4 := store.Update(BridgeTelemetry{
		HomeChargingActive: true,
		ManualHomeCharge:   true,
		CarConnected:       true,
		CarCharging:        true,
		ChargingStatus:     "CHARGING",
		PowerW:             3000,
	}, t0.Add(60*time.Minute))
	if id4 != id1 || sec4 != 3600 || math.Abs(wh4-2250) > 0.1 {
		t.Fatalf("expected resumed update on same session: id=%q sec=%d wh=%.1f", id4, sec4, wh4)
	}

	// Pressing Off closes the session.
	idOff, _, _ := store.Update(BridgeTelemetry{
		HomeChargingActive: false,
		ManualHomeCharge:   false,
		CarConnected:       true,
		ChargingStatus:     "PAUSED",
		PowerW:             0,
	}, t0.Add(65*time.Minute))
	if idOff != "" {
		t.Fatalf("expected session to close when manual home charge is turned off, got %q", idOff)
	}
	list := store.List()
	if len(list) != 1 || list[0].Active || list[0].ID != id1 {
		t.Fatalf("expected 1 closed session %q, got %+v", id1, list)
	}
}

func TestStaleCarDataIsNotTrusted(t *testing.T) {
	cfg := testBaseConfig(t)
	cfg.EnableVolvo = true
	state := NewAppState(cfg)
	state.SetPhase2Status(true, true, "running", "active")
	old := time.Now().Add(-time.Hour)
	fresh := time.Now()
	st := VolvoState{Available: true, ChargerConnectionStatus: "CONNECTED", ChargingStatus: "CHARGING", LastSuccessAt: &fresh}
	if tel := state.UpdateVolvo(st); !tel.CarCharging {
		t.Fatalf("fresh data should show charging: %+v", tel)
	}
	st.LastSuccessAt = &old
	if tel := state.UpdateVolvo(st); tel.CarCharging || tel.CarConnected || tel.PowerW != 0 {
		t.Fatalf("stale data must not report charging: %+v", tel)
	}
}

func TestConfigValidateEEBUSPowerLimits(t *testing.T) {
	for _, c := range []struct{ min, max float64 }{{-1, 1000}, {2000, 1000}, {0, 0}} {
		cfg := testBaseConfig(t)
		cfg.EEBUSMinPowerW, cfg.EEBUSMaxPowerW = c.min, c.max
		if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "power limits") {
			t.Errorf("min=%v max=%v should be rejected for power limits, got %v", c.min, c.max, err)
		}
	}
	if err := testBaseConfig(t).Validate(); err != nil && strings.Contains(err.Error(), "power limits") {
		t.Fatalf("default power limits must be valid: %v", err)
	}
}

func TestIsValidSKI(t *testing.T) {
	good := "0123456789abcdef0123456789ABCDEF01234567"
	if !isValidSKI(good) {
		t.Fatal("valid SKI rejected")
	}
	for _, bad := range []string{"", "abc", good + "0", strings.Repeat("g", 40)} {
		if isValidSKI(bad) {
			t.Errorf("%q should be invalid", bad)
		}
	}
}

func TestWriteFileAtomicConcurrent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "f.json")
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := writeFileAtomic(path, []byte(`{"ok":true}`), 0o600); err != nil {
				t.Errorf("write: %v", err)
			}
		}()
	}
	wg.Wait()
	if b, _ := os.ReadFile(path); string(b) != `{"ok":true}` {
		t.Fatalf("unexpected content %q", b)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("leftover temp files: %v", entries)
	}
}

func TestFuseTelemetryStalenessAndTeslaOnly(t *testing.T) {
	baseNow := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	at14mAgo := baseNow.Add(-14 * time.Minute)
	at11mAgo := baseNow.Add(-11 * time.Minute)
	at40mAgo := baseNow.Add(-40 * time.Minute)
	soc := 58.0

	// 1. Healthy 15m idle poll at age 14m (no errors) MUST remain usable.
	out := FuseTelemetry(FusionInput{
		Now:                   baseNow,
		CarEnabled:            true,
		CarProviderID:         "volvo",
		CarActivePollInterval: 20 * time.Second,
		CarIdlePollInterval:   15 * time.Minute,
		CarState: CarState{
			Available:               true,
			ChargerConnectionStatus: "CONNECTED",
			ChargingStatus:          "IDLE",
			BatteryChargeLevel:      &soc,
			LastSuccessAt:           &at14mAgo,
		},
	}, DefaultPowerEstimator{})
	if !out.Telemetry.CarConnected || out.Telemetry.SocPercent == nil || *out.Telemetry.SocPercent != 58 {
		t.Fatalf("healthy 14m-old idle poll must stay usable, got %+v", out.Telemetry)
	}

	// 2. Failing API at age 11m (LastError != "") MUST be treated as stale.
	outFail := FuseTelemetry(FusionInput{
		Now:                   baseNow,
		CarEnabled:            true,
		CarProviderID:         "volvo",
		CarActivePollInterval: 20 * time.Second,
		CarIdlePollInterval:   15 * time.Minute,
		CarState: CarState{
			Available:               true,
			ChargerConnectionStatus: "CONNECTED",
			ChargingStatus:          "CHARGING",
			LastSuccessAt:           &at11mAgo,
			LastError:               "HTTP 429",
		},
	}, DefaultPowerEstimator{})
	if outFail.Telemetry.CarConnected || outFail.Telemetry.CarCharging || outFail.Telemetry.PowerW != 0 {
		t.Fatalf("failing 11m-old poll must be stale, got %+v", outFail.Telemetry)
	}

	// 3. Unpolled data at age 40m (even without LastError) MUST be stale.
	outOld := FuseTelemetry(FusionInput{
		Now:                   baseNow,
		CarEnabled:            true,
		CarProviderID:         "volvo",
		CarActivePollInterval: 20 * time.Second,
		CarIdlePollInterval:   15 * time.Minute,
		CarState: CarState{
			Available:               true,
			ChargerConnectionStatus: "CONNECTED",
			ChargingStatus:          "CHARGING",
			LastSuccessAt:           &at40mAgo,
		},
	}, DefaultPowerEstimator{})
	if outOld.Telemetry.CarConnected || outOld.Telemetry.CarCharging || outOld.Telemetry.PowerW != 0 {
		t.Fatalf("40m-old poll must be stale, got %+v", outOld.Telemetry)
	}

	// 4. Tesla-only AppState must fuse CONNECTED / CHARGING / 7400 W cleanly.
	cfg := testBaseConfig(t)
	cfg.EnableTesla = true
	cfg.EnableVolvo = false
	cfg.TeslaPollInterval = 60 * time.Second
	state := NewAppState(cfg)
	state.SetPhase2Status(true, true, "running", "active")
	state.SetManualHomeCharge(true)
	pwr := 7400.0
	now := time.Now().UTC()
	tel := state.UpdateCar("Tesla", CarState{
		Available:               true,
		ChargerConnectionStatus: "CONNECTED",
		ChargingStatus:          "CHARGING",
		ChargingPowerW:          &pwr,
		LastSuccessAt:           &now,
	})
	if !tel.HomeChargingActive || !tel.CarCharging || tel.PowerW != 7400 || tel.PowerSource != "car_power" || tel.CarProvider != "tesla" {
		t.Fatalf("unexpected tesla-only fused telemetry: %+v", tel)
	}
	if tel.OperatingState != model.DeviceDiagnosisOperatingStateTypeNormalOperation {
		t.Fatalf("expected NormalOperation, got %v", tel.OperatingState)
	}
}

func TestPowerEstimatorPriorityChain(t *testing.T) {
	est := DefaultPowerEstimator{}
	pCar := 6900.0
	pZero := 0.0
	limit16A := 16

	cases := []struct {
		name       string
		in         PowerEstimateInput
		wantPower  float64
		wantSource string
	}{
		{
			name: "meter overrides car power",
			in: PowerEstimateInput{
				HomeChargingActive: true,
				ShellyActivePower:  true,
				ShellyState:        ShellyState{PowerW: 7120, PhasePowersW: map[string]float64{"a": 7120}},
				CarEnabled:         true,
				CarUsable:          true,
				CarCharging:        true,
				CarState:           CarState{ChargingPowerW: &pCar},
			},
			wantPower:  7120,
			wantSource: "meter",
		},
		{
			name: "car power positive",
			in: PowerEstimateInput{
				HomeChargingActive: true,
				CarEnabled:         true,
				CarUsable:          true,
				CarCharging:        true,
				CarState:           CarState{ChargingPowerW: &pCar, ChargingCurrentLimitA: &limit16A},
				MinPowerW:          4140,
				MaxPowerW:          11000,
			},
			wantPower:  6900,
			wantSource: "car_power",
		},
		{
			name: "explicit zero car power respected",
			in: PowerEstimateInput{
				HomeChargingActive: true,
				CarEnabled:         true,
				CarUsable:          true,
				CarCharging:        true,
				CarState:           CarState{ChargingPowerW: &pZero, ChargingCurrentLimitA: &limit16A},
				MinPowerW:          4140,
				MaxPowerW:          11000,
			},
			wantPower:  0,
			wantSource: "car_power",
		},
		{
			name: "current limit 3-phase clamped to max",
			in: PowerEstimateInput{
				HomeChargingActive: true,
				CarEnabled:         true,
				CarUsable:          true,
				CarCharging:        true,
				CarState:           CarState{ChargingCurrentLimitA: &limit16A},
				MinPowerW:          4140,
				MaxPowerW:          11000,
			},
			wantPower:  11000,
			wantSource: "car_current_limit",
		},
		{
			name: "current limit 1-phase",
			in: PowerEstimateInput{
				HomeChargingActive: true,
				SinglePhase:        true,
				CarEnabled:         true,
				CarUsable:          true,
				CarCharging:        true,
				CarState:           CarState{ChargingCurrentLimitA: &limit16A},
				MinPowerW:          1380,
				MaxPowerW:          3680,
			},
			wantPower:  3680,
			wantSource: "car_current_limit",
		},
		{
			name: "configured min fallback",
			in: PowerEstimateInput{
				HomeChargingActive: true,
				CarEnabled:         true,
				CarUsable:          true,
				CarCharging:        true,
				MinPowerW:          4140,
				MaxPowerW:          11000,
			},
			wantPower:  4140,
			wantSource: "configured_min",
		},
		{
			name: "phase1 manual stays zero",
			in: PowerEstimateInput{
				HomeChargingActive: true,
				CarEnabled:         false,
				MinPowerW:          4140,
				MaxPowerW:          11000,
			},
			wantPower:  0,
			wantSource: "none",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := est.EstimateHomePower(tc.in)
			if got.Source != tc.wantSource || math.Abs(got.PowerW-tc.wantPower) > 0.01 {
				t.Fatalf("got (%.2f W, %q), want (%.2f W, %q)", got.PowerW, got.Source, tc.wantPower, tc.wantSource)
			}
		})
	}
}

func TestVolvoUnitPauseAndErrorPaths(t *testing.T) {
	mode := "kw_paused"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode {
		case "kw_paused":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"chargerConnectionStatus": {"status":"OK","value":"CONNECTED"},
				"chargingStatus": {"status":"OK","value":"CHARGING"},
				"chargerPowerStatus": {"status":"OK","value":"NO_POWER_AVAILABLE"},
				"chargingPower": {"status":"OK","value":0,"unit":"kW"}
			}`))
		case "kw_value":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"chargerConnectionStatus": {"status":"OK","value":"CONNECTED"},
				"chargingStatus": {"status":"OK","value":"CHARGING"},
				"chargingPower": {"status":"OK","value":7.36,"unit":"kW"}
			}`))
		case "http_500":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`boom`))
		case "http_429":
			w.Header().Set("Retry-After", "120")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`rate limited`))
		case "bad_json":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{not-json`))
		case "http_401":
			w.WriteHeader(http.StatusUnauthorized)
		}
	}))
	defer srv.Close()

	cfg := testBaseConfig(t)
	cfg.EnableVolvo = true
	cfg.VolvoVIN = "YV1TESTVIN0000099"
	cfg.VolvoAPIKey = "vcc-key"
	cfg.VolvoAccessToken = "tok"
	cfg.VolvoAPIBaseURL = srv.URL
	cfg.VolvoTokenURL = srv.URL + "/token"

	logger := NewRingLogger(LevelInfo)
	logger.SetOutput(io.Discard)
	poller, err := NewVolvoPoller(cfg, logger, srv.Client())
	if err != nil {
		t.Fatalf("NewVolvoPoller: %v", err)
	}

	st, err := poller.PollOnce(context.Background())
	if err != nil || st.ChargingStatus != "PAUSED" {
		t.Fatalf("expected NO_POWER_AVAILABLE + 0kW to normalize CHARGING->PAUSED, got status=%q err=%v", st.ChargingStatus, err)
	}

	mode = "kw_value"
	st, err = poller.PollOnce(context.Background())
	if err != nil || st.ChargingPowerW == nil || math.Abs(*st.ChargingPowerW-7360) > 0.01 {
		t.Fatalf("expected 7.36 kW -> 7360 W, got %+v err=%v", st.ChargingPowerW, err)
	}

	mode = "http_500"
	if _, err := poller.PollOnce(context.Background()); err == nil {
		t.Fatal("expected error on HTTP 500")
	}

	mode = "http_429"
	_, err = poller.PollOnce(context.Background())
	var apiErr *apiHTTPStatusError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != 429 || apiErr.RetryAfter != 120*time.Second {
		t.Fatalf("expected 429 Retry-After 120s, got %#v", err)
	}

	mode = "bad_json"
	if _, err := poller.PollOnce(context.Background()); err == nil {
		t.Fatal("expected error on malformed JSON")
	}

	mode = "http_401"
	if _, err := poller.PollOnce(context.Background()); err == nil {
		t.Fatal("expected error on 401 without refresh creds")
	}
}

func TestOAuthStatePreservationAndDirectToken(t *testing.T) {
	var tokenMode string
	var attempts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts++
		w.Header().Set("Content-Type", "application/json")
		switch tokenMode {
		case "500":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"server_error"}`))
		case "invalid_grant":
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"code expired"}`))
		default:
			_, _ = w.Write([]byte(`{"access_token":"acc-new","refresh_token":"ref-keep","token_type":"Bearer","expires_in":3600}`))
		}
	}))
	defer srv.Close()

	cfg := testBaseConfig(t)
	cfg.EnableVolvo = true
	cfg.VolvoVIN = "YV1TESTVIN0000100"
	cfg.VolvoAPIKey = "vcc-key"
	cfg.VolvoClientID = "cid"
	cfg.VolvoClientSecret = "csec"
	cfg.VolvoTokenURL = srv.URL + "/token"

	logger := NewRingLogger(LevelInfo)
	logger.SetOutput(io.Discard)
	poller, err := NewVolvoPoller(cfg, logger, srv.Client())
	if err != nil {
		t.Fatalf("NewVolvoPoller: %v", err)
	}

	// Callback URL with error parameter returns descriptive error.
	if err := poller.ExchangeOAuthCode(context.Background(), "http://localhost/cb?error=access_denied&error_description=user+cancelled", "http://localhost/cb", ""); err == nil || !strings.Contains(err.Error(), "access_denied") {
		t.Fatalf("expected access_denied error, got %v", err)
	}

	// Transient HTTP 500 preserves CSRF state so retry succeeds.
	_, state, err := poller.BuildOAuthAuthURL("http://localhost/cb")
	if err != nil {
		t.Fatal(err)
	}
	tokenMode = "500"
	if err := poller.ExchangeOAuthCode(context.Background(), "code-1", "http://localhost/cb", state); err == nil {
		t.Fatal("expected 500 error")
	}
	tokenMode = "ok"
	if err := poller.ExchangeOAuthCode(context.Background(), "code-1", "http://localhost/cb", state); err != nil {
		t.Fatalf("retry after 500 should succeed with preserved state, got %v", err)
	}

	// SaveDirectAccessToken MUST preserve existing refresh token.
	if err := poller.SaveDirectAccessToken("Bearer temp-direct-tok"); err != nil {
		t.Fatalf("SaveDirectAccessToken: %v", err)
	}
	status := poller.OAuthStatus()
	if !status.HasAccessToken || !status.HasRefreshToken {
		t.Fatalf("expected direct access token to preserve refresh token, got %+v", status)
	}

	// invalid_grant consumes CSRF state so retry fails locally without extra HTTP call.
	_, state2, err := poller.BuildOAuthAuthURL("http://localhost/cb")
	if err != nil {
		t.Fatal(err)
	}
	tokenMode = "invalid_grant"
	if err := poller.ExchangeOAuthCode(context.Background(), "code-dead", "http://localhost/cb", state2); err == nil {
		t.Fatal("expected invalid_grant error")
	}
	before := attempts
	if err := poller.ExchangeOAuthCode(context.Background(), "code-dead", "http://localhost/cb", state2); err == nil || !strings.Contains(err.Error(), "invalid or expired") {
		t.Fatalf("expected consumed state error, got %v", err)
	}
	if attempts != before {
		t.Fatalf("consumed state should not trigger HTTP call")
	}
}

func TestOAuthStatusDoesNotBlockDuringRefresh(t *testing.T) {
	refreshStarted := make(chan struct{})
	releaseRefresh := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			close(refreshStarted)
			<-releaseRefresh
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"acc-refreshed","refresh_token":"ref-2","expires_in":3600}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	cfg := testBaseConfig(t)
	cfg.EnableVolvo = true
	cfg.VolvoVIN = "YV1TESTVIN0000101"
	cfg.VolvoAPIKey = "vcc-key"
	cfg.VolvoClientID = "cid"
	cfg.VolvoClientSecret = "csec"
	cfg.VolvoRefreshToken = "ref-1"
	cfg.VolvoTokenURL = srv.URL + "/token"
	cfg.VolvoAPIBaseURL = srv.URL

	logger := NewRingLogger(LevelInfo)
	logger.SetOutput(io.Discard)
	poller, err := NewVolvoPoller(cfg, logger, srv.Client())
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := poller.auth.ensureAccessToken(context.Background(), true)
		done <- err
	}()

	<-refreshStarted
	start := time.Now()
	_ = poller.OAuthStatus()
	elapsed := time.Since(start)
	close(releaseRefresh)

	if err := <-done; err != nil {
		t.Fatalf("ensureAccessToken failed: %v", err)
	}
	if elapsed > 30*time.Millisecond {
		t.Fatalf("OAuthStatus blocked during HTTP refresh for %v", elapsed)
	}
}

func TestTeslaRefreshFailurePath(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/oauth2/v3/token" {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"revoked"}`))
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()

	cfg := testBaseConfig(t)
	cfg.EnableTesla = true
	cfg.TeslaVIN = "5YJ3E1EA7JF000099"
	cfg.TeslaClientID = "cid"
	cfg.TeslaClientSecret = "csec"
	cfg.TeslaAccessToken = "old-access"
	cfg.TeslaRefreshToken = "old-refresh"
	cfg.TeslaTokenURL = srv.URL + "/oauth2/v3/token"
	cfg.TeslaAPIBaseURL = srv.URL

	logger := NewRingLogger(LevelInfo)
	logger.SetOutput(io.Discard)
	poller, err := NewTeslaPoller(cfg, logger, srv.Client())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := poller.PollOnce(context.Background()); err == nil || !strings.Contains(err.Error(), "invalid_grant") {
		t.Fatalf("expected invalid_grant refresh failure, got %v", err)
	}
}

func TestComputeBackoffInterval(t *testing.T) {
	base := 20 * time.Second
	if got := computeBackoffInterval(base, 0, 0, 15*time.Minute); got != 20*time.Second {
		t.Fatalf("attempt 0: got %v", got)
	}
	if got := computeBackoffInterval(base, 1, 0, 15*time.Minute); got != 20*time.Second {
		t.Fatalf("attempt 1: got %v", got)
	}
	if got := computeBackoffInterval(base, 2, 0, 15*time.Minute); got != 40*time.Second {
		t.Fatalf("attempt 2: got %v", got)
	}
	if got := computeBackoffInterval(base, 20, 0, 15*time.Minute); got != 15*time.Minute {
		t.Fatalf("cap: got %v", got)
	}
	if got := computeBackoffInterval(base, 1, 120*time.Second, 15*time.Minute); got != 120*time.Second {
		t.Fatalf("retry-after override: got %v", got)
	}
	if got := computeBackoffInterval(base, 1, 2*time.Hour, 15*time.Minute); got != 30*time.Minute {
		t.Fatalf("retry-after cap: got %v", got)
	}
}

func TestConfigTokenFileValidation(t *testing.T) {
	cfg := testBaseConfig(t)
	cfg.EnableVolvo = true
	cfg.VolvoVIN = "YV1TESTVIN0000200"
	cfg.VolvoAPIKey = "vcc-key"
	cfg.VolvoClientID = "cid"
	cfg.VolvoClientSecret = "csec"

	// Empty JSON object -> not configured.
	if err := os.WriteFile(cfg.VolvoTokenFile(), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if ok, _ := cfg.VolvoConfigured(); ok {
		t.Fatal("empty volvo_token.json must not count as configured")
	}

	// Corrupt JSON -> not configured.
	if err := os.WriteFile(cfg.VolvoTokenFile(), []byte(`{bad`), 0o600); err != nil {
		t.Fatal(err)
	}
	if ok, _ := cfg.VolvoConfigured(); ok {
		t.Fatal("corrupt volvo_token.json must not count as configured")
	}

	// Valid direct token JSON -> configured.
	if err := os.WriteFile(cfg.VolvoTokenFile(), []byte(`{"access_token":"live-direct"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if ok, _ := cfg.VolvoConfigured(); !ok {
		t.Fatal("valid direct access_token in volvo_token.json should count as configured")
	}

	// Same check for Tesla.
	tcfg := testBaseConfig(t)
	tcfg.EnableTesla = true
	tcfg.TeslaVIN = "5YJ3E1EA7JF000200"
	tcfg.TeslaClientID = "cid"
	tcfg.TeslaClientSecret = "csec"
	if err := os.WriteFile(tcfg.TeslaTokenFile(), []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if ok, _ := tcfg.TeslaConfigured(); ok {
		t.Fatal("empty tesla_token.json must not count as configured")
	}
	if err := os.WriteFile(tcfg.TeslaTokenFile(), []byte(`{"refresh_token":"r-tok"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if ok, _ := tcfg.TeslaConfigured(); !ok {
		t.Fatal("valid refresh_token in tesla_token.json should count as configured")
	}
}

func TestSessionsEndpointQueryValidationAndTimezone(t *testing.T) {
	ws, h := newTestHandler(t)
	boundary := time.Date(2026, 12, 31, 23, 30, 0, 0, time.UTC)
	ws.SetSessionsHandler(func() []ChargingSession {
		return []ChargingSession{
			{ID: "nye-utc", StartedAt: boundary, Location: "home", AtHome: true, EnergyWh: 5000},
		}
	})

	for _, path := range []string{
		"/api/sessions?year=abc",
		"/api/sessions?year=1800",
		"/api/sessions?month=13",
		"/api/sessions?month=0",
		"/api/sessions?tz=Invalid/Zone",
	} {
		if w := doReq(h, http.MethodGet, path, "", ""); w.Code != http.StatusBadRequest {
			t.Errorf("%s: want 400 got %d (%s)", path, w.Code, w.Body.String())
		}
	}

	// 2026-12-31T23:30:00Z is 2027-01-01T00:30:00+01:00 in Europe/Amsterdam.
	w := doReq(h, http.MethodGet, "/api/sessions?year=2027&month=1&tz=Europe/Amsterdam", "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("tz filter failed: %d %s", w.Code, w.Body.String())
	}
	var got []ChargingSession
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode sessions: %v", err)
	}
	if len(got) != 1 || got[0].ID != "nye-utc" {
		t.Fatalf("expected nye-utc in Jan 2027 Europe/Amsterdam, got %+v", got)
	}
}

func TestVolvoChargingAlwaysPolls20sAndNormalizesStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"chargerConnectionStatus": {"status":"OK","value":"CONNECTED"},
			"chargingSystemStatus": {"status":"OK","value":"CHARGING_SYSTEM_CHARGING"}
		}`))
	}))
	defer srv.Close()

	logger := NewRingLogger(LevelInfo)
	logger.SetOutput(io.Discard)

	for _, activeInterval := range []time.Duration{15 * time.Second, 60 * time.Second} {
		cfg := testBaseConfig(t)
		cfg.EnableVolvo = true
		cfg.VolvoVIN = "YV1TESTVIN0000300"
		cfg.VolvoAPIKey = "vcc-key"
		cfg.VolvoAccessToken = "tok"
		cfg.VolvoAPIBaseURL = srv.URL
		cfg.VolvoPollInterval = activeInterval

		poller, err := NewVolvoPoller(cfg, logger, srv.Client())
		if err != nil {
			t.Fatalf("NewVolvoPoller: %v", err)
		}
		st, err := poller.PollOnce(context.Background())
		if err != nil {
			t.Fatalf("PollOnce failed: %v", err)
		}
		if st.ChargingStatus != "CHARGING" {
			t.Fatalf("expected CHARGING_SYSTEM_CHARGING -> CHARGING, got %q", st.ChargingStatus)
		}
		gotInterval, gotMode := poller.adaptiveInterval(st, false)
		if gotMode != "charging" || gotInterval != 20*time.Second {
			t.Fatalf("activeInterval=%s: expected charging/20s, got %s/%s", activeInterval, gotMode, gotInterval)
		}
	}

	// Verify status variant normalization helper directly.
	cases := map[string]string{
		"charging":                      "CHARGING",
		"CHARGING_SYSTEM_CHARGING":      "CHARGING",
		"PROVIDING_POWER":               "CHARGING",
		"CHARGING_SYSTEM_IDLE":          "IDLE",
		"CHARGING_SYSTEM_DONE":          "DONE",
		"CHARGING_SYSTEM_FULLY_CHARGED": "DONE",
		"CHARGING_SYSTEM_PAUSED":        "PAUSED",
		"CHARGING_SYSTEM_SCHEDULED":     "PAUSED",
		"UNKNOWN_STATE":                 "UNKNOWN_STATE",
	}
	for raw, want := range cases {
		if got := normalizeVolvoChargingStatus(raw); got != want {
			t.Errorf("normalizeVolvoChargingStatus(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestActivePhaseSelectionAndPersistence(t *testing.T) {
	est := DefaultPowerEstimator{}
	powerW := 3680.0
	limitA := 16

	// L2 only: all car power, current, and voltage routed to phase b.
	l2 := est.EstimateHomePower(PowerEstimateInput{
		ActivePhases:       []string{"b"},
		MaxPowerW:          11000,
		HomeChargingActive: true,
		CarEnabled:         true,
		CarUsable:          true,
		CarCharging:        true,
		CarState:           CarState{ChargingPowerW: &powerW},
	})
	if l2.PhasePowersW["a"] != 0 || l2.PhasePowersW["b"] != 3680 || l2.PhasePowersW["c"] != 0 {
		t.Fatalf("L2 power split mismatch: %+v", l2.PhasePowersW)
	}
	if l2.PhaseCurrentsA["a"] != 0 || math.Abs(l2.PhaseCurrentsA["b"]-16.0) > 0.01 || l2.PhaseCurrentsA["c"] != 0 {
		t.Fatalf("L2 current split mismatch: %+v", l2.PhaseCurrentsA)
	}
	if l2.PhaseVoltagesV["a"] != 0 || l2.PhaseVoltagesV["b"] != 230 || l2.PhaseVoltagesV["c"] != 0 {
		t.Fatalf("L2 voltage split mismatch: %+v", l2.PhaseVoltagesV)
	}

	// L1 + L2 using current-limit fallback: 2 * 230 * 16 = 7360 W split evenly.
	l12 := est.EstimateHomePower(PowerEstimateInput{
		ActivePhases:       []string{"a", "b"},
		MaxPowerW:          11000,
		HomeChargingActive: true,
		CarEnabled:         true,
		CarUsable:          true,
		CarCharging:        true,
		CarState:           CarState{ChargingCurrentLimitA: &limitA},
	})
	if math.Abs(l12.PowerW-7360) > 0.01 || l12.Source != "car_current_limit" {
		t.Fatalf("L1+L2 current-limit estimate mismatch: %+v", l12)
	}
	if math.Abs(l12.PhasePowersW["a"]-3680) > 0.01 || math.Abs(l12.PhasePowersW["b"]-3680) > 0.01 || l12.PhasePowersW["c"] != 0 {
		t.Fatalf("L1+L2 power split mismatch: %+v", l12.PhasePowersW)
	}

	// Persistence round-trip in control_state.json.
	dataDir := t.TempDir()
	saved := ControlState{VictronControlEnabled: false, ManualHomeCharge: true, ActivePhases: []string{"L2", "l1", "L2"}}
	if err := saveControlState(dataDir, saved); err != nil {
		t.Fatalf("saveControlState: %v", err)
	}
	loaded := loadControlState(dataDir)
	if len(loaded.ActivePhases) != 2 || loaded.ActivePhases[0] != "a" || loaded.ActivePhases[1] != "b" {
		t.Fatalf("expected persisted active phases [a b], got %v", loaded.ActivePhases)
	}

	// HTTP endpoint validation + normalization.
	ws, h := newTestHandler(t)
	ws.SetEEBUSPhasesHandler(func(phases []string) (BridgeTelemetry, []string, error) {
		return ws.state.SetActivePhases(phases)
	})

	for _, body := range []string{`{}`, `{"phases":[]}`, `{"phases":["L4"]}`, `invalid-json`} {
		if w := doReq(h, http.MethodPost, "/api/eebus/phases", "application/json", body); w.Code != http.StatusBadRequest {
			t.Errorf("POST /api/eebus/phases %s: want 400 got %d (%s)", body, w.Code, w.Body.String())
		}
	}

	w := doReq(h, http.MethodPost, "/api/eebus/phases", "application/json", `{"phases":["L2"]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /api/eebus/phases L2 failed: %d %s", w.Code, w.Body.String())
	}
	var resp struct {
		ActivePhases []string `json:"active_phases"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode phases resp: %v", err)
	}
	if len(resp.ActivePhases) != 1 || resp.ActivePhases[0] != "b" {
		t.Fatalf("expected active_phases [b], got %v", resp.ActivePhases)
	}
	snap := ws.state.Snapshot()
	if len(snap.EEBUS.ActivePhases) != 1 || snap.EEBUS.ActivePhases[0] != "b" {
		t.Fatalf("expected status snapshot active_phases [b], got %v", snap.EEBUS.ActivePhases)
	}
}
