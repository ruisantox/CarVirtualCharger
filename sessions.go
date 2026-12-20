package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

const (
	sessionsFilename     = "sessions.json"
	controlStateFilename = "control_state.json"
	maxStoredSessions    = 100
)

type ChargingSession struct {
	ID              string     `json:"id"`
	StartedAt       time.Time  `json:"started_at"`
	EndedAt         *time.Time `json:"ended_at,omitempty"`
	DurationSeconds int64      `json:"duration_seconds"`
	Source          string     `json:"source"`
	StartSocPercent *float64   `json:"start_soc_percent,omitempty"`
	EndSocPercent   *float64   `json:"end_soc_percent,omitempty"`
	PeakPowerW      float64    `json:"peak_power_w"`
	EnergyWh        float64    `json:"energy_wh"`
	Active          bool       `json:"active"`
}

type SessionStore struct {
	mu       sync.Mutex
	path     string
	logger   *RingLogger
	sessions []ChargingSession

	lastSampleAt time.Time
	lastSavedAt  time.Time
}

func NewSessionStore(dataDir string, logger *RingLogger) *SessionStore {
	s := &SessionStore{
		path:   filepath.Join(dataDir, sessionsFilename),
		logger: logger,
	}
	s.load()
	return s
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
		return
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

func sessionSource(t BridgeTelemetry) string {
	switch {
	case t.ManualHomeCharge && t.LastVolvoPollAt != nil:
		return "manual+volvo"
	case t.ManualHomeCharge:
		return "manual"
	case t.Mode == "volvo_only" || t.Mode == "volvo_and_shelly":
		return "volvo"
	default:
		return "auto"
	}
}

func (s *SessionStore) activeIndexLocked() int {
	for i := len(s.sessions) - 1; i >= 0; i-- {
		if s.sessions[i].Active {
			return i
		}
	}
	return -1
}

// Update advances the session store with the latest telemetry snapshot and
// returns the active session ID, duration (seconds), and integrated Wh.
func (s *SessionStore) Update(t BridgeTelemetry, now time.Time) (string, int64, float64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now = now.UTC()
	idx := s.activeIndexLocked()
	dirty := false

	if t.HomeChargingActive {
		if idx == -1 {
			var startSoc *float64
			var endSoc *float64
			if t.SocPercent != nil {
				v1 := *t.SocPercent
				v2 := *t.SocPercent
				startSoc = &v1
				endSoc = &v2
			}
			sess := ChargingSession{
				ID:              fmt.Sprintf("sess-%d", now.UnixNano()),
				StartedAt:       now,
				Source:          sessionSource(t),
				StartSocPercent: startSoc,
				EndSocPercent:   endSoc,
				PeakPowerW:      t.PowerW,
				EnergyWh:        t.SessionEnergyWh,
				Active:          true,
			}
			s.sessions = append(s.sessions, sess)
			idx = len(s.sessions) - 1
			s.lastSampleAt = now
			dirty = true
			if s.logger != nil {
				s.logger.Infof("core", "Started charging session %s (source=%s)", sess.ID, sess.Source)
			}
		} else {
			sess := &s.sessions[idx]
			if now.After(sess.StartedAt) {
				sess.DurationSeconds = int64(now.Sub(sess.StartedAt).Seconds())
			}
			if t.PowerW > sess.PeakPowerW {
				sess.PeakPowerW = t.PowerW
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
			if t.SessionEnergyWh > sess.EnergyWh {
				sess.EnergyWh = t.SessionEnergyWh
			} else if !s.lastSampleAt.IsZero() && now.After(s.lastSampleAt) && t.PowerW > 0 {
				dtHours := now.Sub(s.lastSampleAt).Hours()
				if dtHours > 0 && dtHours < 1 {
					sess.EnergyWh += t.PowerW * dtHours
				}
			}
			s.lastSampleAt = now
		}

		sess := s.sessions[idx]
		if dirty || s.lastSavedAt.IsZero() || now.Sub(s.lastSavedAt) >= 30*time.Second {
			s.saveLocked(now)
		}
		return sess.ID, sess.DurationSeconds, sess.EnergyWh
	}

	if idx != -1 {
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
		s.lastSampleAt = time.Time{}
		s.saveLocked(now)
		if s.logger != nil {
			s.logger.Infof("core", "Closed charging session %s (duration=%ds, energy=%.1f Wh)",
				sess.ID, sess.DurationSeconds, sess.EnergyWh)
		}
	}

	return "", 0, 0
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
		if c.Active && now.After(c.StartedAt) {
			c.DurationSeconds = int64(now.Sub(c.StartedAt).Seconds())
		}
		out[i] = c
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].StartedAt.After(out[j].StartedAt)
	})
	return out
}

type ControlState struct {
	VictronControlEnabled bool `json:"victron_control_enabled"`
	ManualHomeCharge      bool `json:"manual_home_charge"`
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
	return st
}

func saveControlState(dataDir string, st ControlState) error {
	path := filepath.Join(dataDir, controlStateFilename)
	encoded, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, encoded, 0o600)
}
