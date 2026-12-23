package main

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sessionsFilename     = "sessions.json"
	controlStateFilename = "control_state.json"
	maxStoredSessions    = 500
	maxSamplesPerSession = 240
	sampleMinInterval    = 20 * time.Second
)

// SessionSample stores a single time-series point for graphing power and SoC
// over the lifetime of a charging session (both home and away).
type SessionSample struct {
	Timestamp  time.Time `json:"ts"`
	PowerW     float64   `json:"power_w"`
	SocPercent *float64  `json:"soc_percent,omitempty"`
}

type ChargingSession struct {
	ID              string          `json:"id"`
	StartedAt       time.Time       `json:"started_at"`
	EndedAt         *time.Time      `json:"ended_at,omitempty"`
	DurationSeconds int64           `json:"duration_seconds"`
	AtHome          bool            `json:"at_home"`
	Location        string          `json:"location"`
	Vehicle         string          `json:"vehicle,omitempty"`
	ChargingType    string          `json:"charging_type,omitempty"`
	Source          string          `json:"source"`
	StartSocPercent *float64        `json:"start_soc_percent,omitempty"`
	EndSocPercent   *float64        `json:"end_soc_percent,omitempty"`
	StartRangeKm    *int            `json:"start_range_km,omitempty"`
	EndRangeKm      *int            `json:"end_range_km,omitempty"`
	PeakPowerW      float64         `json:"peak_power_w"`
	AvgPowerW       float64         `json:"avg_power_w"`
	EnergyWh        float64         `json:"energy_wh"`
	Samples         []SessionSample `json:"samples,omitempty"`
	Active          bool            `json:"active"`
}

type SessionStore struct {
	mu           sync.Mutex
	path         string
	logger       *RingLogger
	vehicleLabel string
	sessions     []ChargingSession

	lastSampleAt time.Time
	lastSavedAt  time.Time
}

func NewSessionStore(dataDir string, logger *RingLogger) *SessionStore {
	s := &SessionStore{
		path:         filepath.Join(dataDir, sessionsFilename),
		logger:       logger,
		vehicleLabel: "Car",
	}
	s.load()
	return s
}

func (s *SessionStore) SetVehicleLabel(label string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	trimmed := strings.TrimSpace(label)
	if trimmed != "" {
		s.vehicleLabel = trimmed
	}
}

func (s *SessionStore) load() {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		if !os.IsNotExist(err) && s.logger != nil {
			s.logger.Warnf("core", "Could not read %s: %v", s.path, err)
		}
		return
	}
	var loaded []ChargingSession
	if err := json.Unmarshal(raw, &loaded); err != nil {
		if s.logger != nil {
			s.logger.Warnf("core", "Could not parse %s: %v", s.path, err)
		}
		backup := fmt.Sprintf("%s.corrupt-%d", s.path, time.Now().Unix())
		if werr := os.WriteFile(backup, raw, 0o600); werr != nil && s.logger != nil {
			s.logger.Warnf("core", "Could not back up corrupt sessions file: %v", werr)
		}
		return
	}
	// Sessions left active by a previous process cannot be continued reliably.
	for i := range loaded {
		if loaded[i].Active {
			loaded[i].Active = false
			ended := loaded[i].StartedAt.Add(time.Duration(loaded[i].DurationSeconds) * time.Second)
			loaded[i].EndedAt = &ended
		}
	}
	// Backfill legacy sessions created before home/away tracking existed.
	for i := range loaded {
		if loaded[i].Location == "" {
			loaded[i].AtHome = true
			loaded[i].Location = "home"
		} else {
			loaded[i].AtHome = loaded[i].Location == "home"
		}
		if loaded[i].AvgPowerW == 0 && loaded[i].DurationSeconds > 0 && loaded[i].EnergyWh > 0 {
			loaded[i].AvgPowerW = loaded[i].EnergyWh / (float64(loaded[i].DurationSeconds) / 3600.0)
		}
	}
	s.sessions = loaded
}

func (s *SessionStore) saveLocked(now time.Time) {
	if len(s.sessions) > maxStoredSessions {
		s.sessions = s.sessions[len(s.sessions)-maxStoredSessions:]
	}
	encoded, err := json.MarshalIndent(s.sessions, "", "  ")
	if err != nil {
		return
	}
	if err := writeFileAtomic(s.path, encoded, 0o600); err != nil {
		if s.logger != nil {
			s.logger.Warnf("core", "Failed to persist sessions to %s: %v", s.path, err)
		}
		return
	}
	s.lastSavedAt = now
}

func sessionSource(t BridgeTelemetry, atHome bool) string {
	if !atHome {
		if t.ChargingType != "" {
			return "away+" + strings.ToLower(t.ChargingType)
		}
		return "away"
	}
	switch {
	case t.ManualHomeCharge && t.LastVolvoPollAt != nil:
		return "manual+car"
	case t.ManualHomeCharge:
		return "manual"
	case t.Mode == "volvo_only" || t.Mode == "volvo_and_shelly":
		return "car"
	default:
		return "auto"
	}
}

func sessionPowerW(t BridgeTelemetry, atHome bool) float64 {
	if atHome {
		if t.PowerW > 0 {
			return t.PowerW
		}
		if t.CarPowerW != nil && *t.CarPowerW > 0 {
			return *t.CarPowerW
		}
		return 0
	}
	if t.CarPowerW != nil && *t.CarPowerW > 0 {
		return *t.CarPowerW
	}
	if t.CarCharging && t.ChargingCurrentLimitA != nil && *t.ChargingCurrentLimitA > 0 {
		// Away charging without chargingPower: derive nominal AC power from current limit
		// (only when not DC fast charging).
		if !strings.EqualFold(t.ChargingType, "DC") {
			return 3.0 * nominalPhaseVoltageV * float64(*t.ChargingCurrentLimitA)
		}
	}
	return 0
}

func (s *SessionStore) activeIndexLocked() int {
	for i := len(s.sessions) - 1; i >= 0; i-- {
		if s.sessions[i].Active {
			return i
		}
	}
	return -1
}

func updateAvgPower(sess *ChargingSession) {
	if sess.DurationSeconds > 0 && sess.EnergyWh > 0 {
		sess.AvgPowerW = sess.EnergyWh / (float64(sess.DurationSeconds) / 3600.0)
	}
}

func appendSessionSample(sess *ChargingSession, now time.Time, powerW float64, soc *float64, force bool) bool {
	n := len(sess.Samples)
	if n > 0 && !force {
		last := sess.Samples[n-1]
		elapsed := now.Sub(last.Timestamp)
		powerDelta := powerW - last.PowerW
		if powerDelta < 0 {
			powerDelta = -powerDelta
		}
		socChanged := false
		if soc != nil {
			if last.SocPercent == nil || *soc != *last.SocPercent {
				socChanged = true
			}
		}
		if elapsed < sampleMinInterval && powerDelta < 100 && !socChanged {
			return false
		}
	}
	var socCopy *float64
	if soc != nil {
		v := *soc
		socCopy = &v
	}
	sess.Samples = append(sess.Samples, SessionSample{
		Timestamp:  now,
		PowerW:     powerW,
		SocPercent: socCopy,
	})
	if len(sess.Samples) > maxSamplesPerSession {
		// Downsample by keeping first, every second point, and the latest point.
		decimated := make([]SessionSample, 0, maxSamplesPerSession/2+2)
		decimated = append(decimated, sess.Samples[0])
		for i := 1; i < len(sess.Samples)-1; i += 2 {
			decimated = append(decimated, sess.Samples[i])
		}
		decimated = append(decimated, sess.Samples[len(sess.Samples)-1])
		sess.Samples = decimated
	}
	return true
}

func (s *SessionStore) closeSessionLocked(idx int, t BridgeTelemetry, now time.Time) {
	sess := &s.sessions[idx]
	ended := now
	sess.EndedAt = &ended
	sess.Active = false
	if now.After(sess.StartedAt) {
		sess.DurationSeconds = int64(now.Sub(sess.StartedAt).Seconds())
	}
	if t.SocPercent != nil {
		v := *t.SocPercent
		sess.EndSocPercent = &v
	}
	if t.ElectricRangeKm != nil {
		v := *t.ElectricRangeKm
		sess.EndRangeKm = &v
	}
	appendSessionSample(sess, now, sessionPowerW(t, sess.AtHome), t.SocPercent, true)
	updateAvgPower(sess)
	s.lastSampleAt = time.Time{}
	s.saveLocked(now)
	if s.logger != nil {
		s.logger.Infof("core", "Closed %s charging session %s (duration=%ds, energy=%.1f Wh)",
			sess.Location, sess.ID, sess.DurationSeconds, sess.EnergyWh)
	}
}

// Update advances the session store with the latest telemetry snapshot.
// It records BOTH home and away/public charging sessions in /data/sessions.json.
// Only an active HOME session ID, duration, and Wh are returned so away sessions
// never leak into home EEBUS/Victron telemetry.
func (s *SessionStore) Update(t BridgeTelemetry, now time.Time) (string, int64, float64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now = now.UTC()
	idx := s.activeIndexLocked()

	isAway := !t.HomeChargingActive && (t.PublicChargerIgnored || t.CarCharging)
	homeWaiting := !t.HomeChargingActive &&
		!isAway &&
		idx != -1 &&
		s.sessions[idx].AtHome &&
		t.ManualHomeCharge &&
		t.CarConnected &&
		t.ChargingStatus != "DONE" &&
		t.ChargingStatus != "ERROR" &&
		t.ChargerConnectionStatus != "FAULT"
	isHome := t.HomeChargingActive || homeWaiting
	isCharging := isHome || isAway

	if isCharging {
		// If location changed (away <-> home) while a session is open, close the old one first.
		if idx != -1 && s.sessions[idx].AtHome != isHome {
			s.closeSessionLocked(idx, t, now)
			idx = -1
		}

		powerW := sessionPowerW(t, isHome)
		dirty := false

		if idx == -1 {
			location := "away"
			if isHome {
				location = "home"
			}
			var startSoc, endSoc *float64
			if t.SocPercent != nil {
				v1, v2 := *t.SocPercent, *t.SocPercent
				startSoc = &v1
				endSoc = &v2
			}
			var startRange, endRange *int
			if t.ElectricRangeKm != nil {
				r1, r2 := *t.ElectricRangeKm, *t.ElectricRangeKm
				startRange = &r1
				endRange = &r2
			}
			energyWh := 0.0
			if isHome {
				energyWh = t.SessionEnergyWh
			}
			sess := ChargingSession{
				ID:              fmt.Sprintf("sess-%d", now.UnixNano()),
				StartedAt:       now,
				AtHome:          isHome,
				Location:        location,
				Vehicle:         s.vehicleLabel,
				ChargingType:    t.ChargingType,
				Source:          sessionSource(t, isHome),
				StartSocPercent: startSoc,
				EndSocPercent:   endSoc,
				StartRangeKm:    startRange,
				EndRangeKm:      endRange,
				PeakPowerW:      powerW,
				AvgPowerW:       powerW,
				EnergyWh:        energyWh,
				Active:          true,
			}
			appendSessionSample(&sess, now, powerW, t.SocPercent, true)
			s.sessions = append(s.sessions, sess)
			idx = len(s.sessions) - 1
			s.lastSampleAt = now
			dirty = true
			if s.logger != nil {
				s.logger.Infof("core", "Started %s charging session %s (source=%s)", sess.Location, sess.ID, sess.Source)
			}
		} else {
			sess := &s.sessions[idx]
			if now.After(sess.StartedAt) {
				sess.DurationSeconds = int64(now.Sub(sess.StartedAt).Seconds())
			}
			if sess.ChargingType == "" && t.ChargingType != "" {
				sess.ChargingType = t.ChargingType
				dirty = true
			}
			if sess.Vehicle == "" && s.vehicleLabel != "" {
				sess.Vehicle = s.vehicleLabel
			}
			if powerW > sess.PeakPowerW {
				sess.PeakPowerW = powerW
				dirty = true
			}
			if t.SocPercent != nil {
				v := *t.SocPercent
				if sess.StartSocPercent == nil {
					sv := v
					sess.StartSocPercent = &sv
				}
				sess.EndSocPercent = &v
			}
			if t.ElectricRangeKm != nil {
				v := *t.ElectricRangeKm
				if sess.StartRangeKm == nil {
					rv := v
					sess.StartRangeKm = &rv
				}
				sess.EndRangeKm = &v
			}
			if isHome && t.SessionEnergyWh > 0 {
				if t.SessionEnergyWh > sess.EnergyWh {
					sess.EnergyWh = t.SessionEnergyWh
				}
			} else if !s.lastSampleAt.IsZero() && now.After(s.lastSampleAt) && powerW > 0 {
				dtHours := now.Sub(s.lastSampleAt).Hours()
				if dtHours > 0 && dtHours < 1 {
					sess.EnergyWh += powerW * dtHours
				}
			}
			if appendSessionSample(sess, now, powerW, t.SocPercent, false) {
				dirty = true
			}
			updateAvgPower(sess)
			s.lastSampleAt = now
		}

		sess := s.sessions[idx]
		if dirty || s.lastSavedAt.IsZero() || now.Sub(s.lastSavedAt) >= 30*time.Second {
			s.saveLocked(now)
		}
		if sess.AtHome {
			return sess.ID, sess.DurationSeconds, sess.EnergyWh
		}
		return "", 0, 0
	}

	if idx != -1 {
		s.closeSessionLocked(idx, t, now)
	}

	return "", 0, 0
}

// TotalHomeEnergyWh returns cumulative energy (Wh) across all stored home charging
// sessions (including the currently active home session), providing MPC total energy
// when no physical AC meter is configured.
func (s *SessionStore) TotalHomeEnergyWh() float64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	var total float64
	for _, sess := range s.sessions {
		if sess.AtHome && sess.EnergyWh > 0 {
			total += sess.EnergyWh
		}
	}
	return total
}

func (s *SessionStore) List() []ChargingSession {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now().UTC()
	out := make([]ChargingSession, len(s.sessions))
	for i, sess := range s.sessions {
		c := sess
		if sess.EndedAt != nil {
			et := *sess.EndedAt
			c.EndedAt = &et
		}
		if sess.StartSocPercent != nil {
			v := *sess.StartSocPercent
			c.StartSocPercent = &v
		}
		if sess.EndSocPercent != nil {
			v := *sess.EndSocPercent
			c.EndSocPercent = &v
		}
		if sess.StartRangeKm != nil {
			v := *sess.StartRangeKm
			c.StartRangeKm = &v
		}
		if sess.EndRangeKm != nil {
			v := *sess.EndRangeKm
			c.EndRangeKm = &v
		}
		if len(sess.Samples) > 0 {
			samples := make([]SessionSample, len(sess.Samples))
			for j, smp := range sess.Samples {
				sc := smp
				if smp.SocPercent != nil {
					v := *smp.SocPercent
					sc.SocPercent = &v
				}
				samples[j] = sc
			}
			c.Samples = samples
		}
		if c.Active && now.After(c.StartedAt) {
			c.DurationSeconds = int64(now.Sub(c.StartedAt).Seconds())
			updateAvgPower(&c)
		}
		out[i] = c
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].StartedAt.After(out[j].StartedAt)
	})
	return out
}

func (s *SessionStore) Delete(id string) bool {
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	for i, sess := range s.sessions {
		if sess.ID == id {
			s.sessions = append(s.sessions[:i], s.sessions[i+1:]...)
			if sess.Active {
				s.lastSampleAt = time.Time{}
			}
			s.saveLocked(time.Now().UTC())
			if s.logger != nil {
				s.logger.Infof("core", "Deleted charging session %s", id)
			}
			return true
		}
	}
	return false
}

// FilterSessions filters sessions by optional year, month (1..12), and location ("home"|"away")
// using the server's local timezone.
func FilterSessions(list []ChargingSession, year, month int, location string) []ChargingSession {
	return FilterSessionsInLocation(list, year, month, location, time.Local)
}

// FilterSessionsInLocation filters sessions by optional year, month (1..12), and
// location ("home"|"away") evaluated in the specified timezone.
func FilterSessionsInLocation(list []ChargingSession, year, month int, location string, loc *time.Location) []ChargingSession {
	if loc == nil {
		loc = time.Local
	}
	locFilter := strings.ToLower(strings.TrimSpace(location))
	if locFilter == "all" {
		locFilter = ""
	}
	out := make([]ChargingSession, 0, len(list))
	for _, sess := range list {
		started := sess.StartedAt.In(loc)
		if year > 0 && started.Year() != year {
			continue
		}
		if month >= 1 && month <= 12 && int(started.Month()) != month {
			continue
		}
		if locFilter != "" && strings.ToLower(sess.Location) != locFilter {
			continue
		}
		out = append(out, sess)
	}
	return out
}

// SessionsToCSV encodes charging sessions in an evcc-style CSV format.
func SessionsToCSV(list []ChargingSession) []byte {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{
		"id",
		"created",
		"finished",
		"duration_s",
		"location",
		"at_home",
		"vehicle",
		"charging_type",
		"source",
		"start_soc_pct",
		"end_soc_pct",
		"start_range_km",
		"end_range_km",
		"charged_kwh",
		"avg_power_w",
		"peak_power_w",
	})
	for _, sess := range list {
		finished := ""
		if sess.EndedAt != nil {
			finished = sess.EndedAt.Format(time.RFC3339)
		}
		startSoc, endSoc := "", ""
		if sess.StartSocPercent != nil {
			startSoc = strconv.FormatFloat(*sess.StartSocPercent, 'f', 1, 64)
		}
		if sess.EndSocPercent != nil {
			endSoc = strconv.FormatFloat(*sess.EndSocPercent, 'f', 1, 64)
		}
		startRange, endRange := "", ""
		if sess.StartRangeKm != nil {
			startRange = strconv.Itoa(*sess.StartRangeKm)
		}
		if sess.EndRangeKm != nil {
			endRange = strconv.Itoa(*sess.EndRangeKm)
		}
		_ = w.Write([]string{
			sess.ID,
			sess.StartedAt.Format(time.RFC3339),
			finished,
			strconv.FormatInt(sess.DurationSeconds, 10),
			sess.Location,
			strconv.FormatBool(sess.AtHome),
			sess.Vehicle,
			sess.ChargingType,
			sess.Source,
			startSoc,
			endSoc,
			startRange,
			endRange,
			strconv.FormatFloat(sess.EnergyWh/1000.0, 'f', 3, 64),
			strconv.FormatFloat(sess.AvgPowerW, 'f', 1, 64),
			strconv.FormatFloat(sess.PeakPowerW, 'f', 1, 64),
		})
	}
	w.Flush()
	return buf.Bytes()
}

type ControlState struct {
	VictronControlEnabled bool     `json:"victron_control_enabled"`
	ManualHomeCharge      bool     `json:"manual_home_charge"`
	ActivePhases          []string `json:"active_phases,omitempty"`
}

// normalizeActivePhases canonicalizes phase identifiers ("a"/"l1", "b"/"l2",
// "c"/"l3") into deduplicated, sorted keys ("a", "b", "c").
func normalizeActivePhases(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, 3)
	for _, item := range raw {
		switch strings.ToLower(strings.TrimSpace(item)) {
		case "a", "l1", "1":
			seen["a"] = true
		case "b", "l2", "2":
			seen["b"] = true
		case "c", "l3", "3":
			seen["c"] = true
		default:
			return nil, fmt.Errorf("invalid phase %q (expected L1, L2, or L3)", item)
		}
	}
	out := make([]string, 0, len(seen))
	for _, key := range []string{"a", "b", "c"} {
		if seen[key] {
			out = append(out, key)
		}
	}
	return out, nil
}

func defaultControlState() ControlState {
	return ControlState{
		VictronControlEnabled: false,
		ManualHomeCharge:      false,
	}
}

func loadControlState(dataDir string) ControlState {
	path := filepath.Join(dataDir, controlStateFilename)
	raw, err := os.ReadFile(path)
	if err != nil {
		return defaultControlState()
	}
	st := defaultControlState()
	if err := json.Unmarshal(raw, &st); err != nil {
		return defaultControlState()
	}
	if normalized, err := normalizeActivePhases(st.ActivePhases); err == nil {
		st.ActivePhases = normalized
	} else {
		st.ActivePhases = nil
	}
	return st
}

func saveControlState(dataDir string, st ControlState) error {
	path := filepath.Join(dataDir, controlStateFilename)
	if normalized, err := normalizeActivePhases(st.ActivePhases); err == nil {
		st.ActivePhases = normalized
	}
	encoded, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, encoded, 0o600)
}
