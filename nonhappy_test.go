package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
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
