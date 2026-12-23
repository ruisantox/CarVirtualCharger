package main

import (
	"time"

	"github.com/enbility/spine-go/model"
)

const (
	defaultIdleStaleFloor   = 35 * time.Minute
	defaultActiveStaleFloor = 10 * time.Minute
	nominalPhaseVoltageV    = 230.0
)

// PowerEstimateInput supplies measured meter data and normalized Car API state
// to a PowerEstimator implementation.
type PowerEstimateInput struct {
	SinglePhase        bool
	ActivePhases       []string
	MinPowerW          float64
	MaxPowerW          float64
	HomeChargingActive bool
	ShellyActivePower  bool
	ShellyState        ShellyState
	CarEnabled         bool
	CarUsable          bool
	CarCharging        bool
	CarState           CarState
}

// DerivedPowerEstimate carries total power, per-phase estimates, and the
// provenance of the power value ("meter", "car_power", "car_current_limit",
// "configured_min", or "none").
type DerivedPowerEstimate struct {
	PowerW         float64
	Source         string
	PhasePowersW   map[string]float64
	PhaseCurrentsA map[string]float64
	PhaseVoltagesV map[string]float64
}

// PowerEstimator abstracts how home charging power is measured or derived when
// no local AC hardware meter is present.
type PowerEstimator interface {
	EstimateHomePower(in PowerEstimateInput) DerivedPowerEstimate
}

// DefaultPowerEstimator resolves home charging power in strict fidelity order:
//  1. Measured local AC meter (if active)
//  2. Car API reported chargingPower (respecting explicit 0 W)
//  3. Derived from Car API chargingCurrentLimit (clamped to EEBUSMaxPowerW)
//  4. Configured EEBUSMinPowerW nominal fallback
//  5. 0 W ("none")
type DefaultPowerEstimator struct{}

func resolveActivePhases(configured []string, singlePhase bool, maxPowerW float64) []string {
	if normalized, err := normalizeActivePhases(configured); err == nil && len(normalized) > 0 {
		return normalized
	}
	if singlePhase || (maxPowerW > 0 && maxPowerW <= 4600) {
		return []string{"a"}
	}
	return []string{"a", "b", "c"}
}

func (DefaultPowerEstimator) EstimateHomePower(in PowerEstimateInput) DerivedPowerEstimate {
	zero := DerivedPowerEstimate{
		PowerW:         0,
		Source:         "none",
		PhasePowersW:   map[string]float64{"a": 0, "b": 0, "c": 0},
		PhaseCurrentsA: map[string]float64{"a": 0, "b": 0, "c": 0},
		PhaseVoltagesV: map[string]float64{"a": 0, "b": 0, "c": 0},
	}

	if in.ShellyActivePower {
		return DerivedPowerEstimate{
			PowerW:         in.ShellyState.PowerW,
			Source:         "meter",
			PhasePowersW:   copyFloatMap(in.ShellyState.PhasePowersW),
			PhaseCurrentsA: copyFloatMap(in.ShellyState.PhaseCurrentsA),
			PhaseVoltagesV: copyFloatMap(in.ShellyState.PhaseVoltagesV),
		}
	}

	if !in.HomeChargingActive {
		return zero
	}

	selectedPhases := resolveActivePhases(in.ActivePhases, in.SinglePhase, in.MaxPowerW)
	phaseCount := float64(len(selectedPhases))

	if in.CarEnabled && in.CarUsable && in.CarState.ChargingPowerW != nil {
		powerW := *in.CarState.ChargingPowerW
		if powerW <= 0 {
			out := zero
			out.Source = "car_power"
			return out
		}
		return splitACPowerPhases(powerW, selectedPhases, "car_power")
	}

	if in.CarEnabled && in.CarUsable && in.CarCharging && in.CarState.ChargingCurrentLimitA != nil && *in.CarState.ChargingCurrentLimitA > 0 {
		powerW := phaseCount * nominalPhaseVoltageV * float64(*in.CarState.ChargingCurrentLimitA)
		if in.MaxPowerW > 0 && powerW > in.MaxPowerW {
			powerW = in.MaxPowerW
		}
		return splitACPowerPhases(powerW, selectedPhases, "car_current_limit")
	}

	if in.CarEnabled && in.CarUsable && in.CarCharging && in.MinPowerW > 0 {
		return splitACPowerPhases(in.MinPowerW, selectedPhases, "configured_min")
	}

	return zero
}

func splitACPowerPhases(powerW float64, phases []string, source string) DerivedPowerEstimate {
	if len(phases) == 0 {
		phases = []string{"a", "b", "c"}
	}
	perPhaseW := powerW / float64(len(phases))
	perPhaseA := perPhaseW / nominalPhaseVoltageV
	powers := map[string]float64{"a": 0, "b": 0, "c": 0}
	currents := map[string]float64{"a": 0, "b": 0, "c": 0}
	voltages := map[string]float64{"a": 0, "b": 0, "c": 0}
	for _, p := range phases {
		powers[p] = perPhaseW
		currents[p] = perPhaseA
		voltages[p] = nominalPhaseVoltageV
	}
	return DerivedPowerEstimate{
		PowerW:         powerW,
		Source:         source,
		PhasePowersW:   powers,
		PhaseCurrentsA: currents,
		PhaseVoltagesV: voltages,
	}
}

// isCarDataUsable applies a poll-interval-aware staleness threshold so healthy
// 15-minute idle polls are never treated as stale while sustained API outages
// clear old CHARGING state back to Standby / 0 W.
func isCarDataUsable(st CarState, now time.Time, activePollInterval, idlePollInterval time.Duration) bool {
	if !st.Available {
		return false
	}
	if st.LastSuccessAt == nil {
		return true
	}
	age := now.Sub(*st.LastSuccessAt)
	if st.LastError != "" {
		limit := maxDuration(3*activePollInterval, defaultActiveStaleFloor)
		return age <= limit
	}
	limit := maxDuration(2*maxDuration(idlePollInterval, activePollInterval)+5*time.Minute, defaultIdleStaleFloor)
	return age <= limit
}

// FusionInput captures all inputs required to compute BridgeTelemetry purely.
type FusionInput struct {
	Now                   time.Time
	CarEnabled            bool
	CarProviderID         string
	CarActivePollInterval time.Duration
	CarIdlePollInterval   time.Duration
	CarState              CarState

	ShellyEnabled         bool
	ShellySinglePhase     bool
	ActivePhases          []string
	ShellyActiveThreshold float64
	ShellyState           ShellyState

	MinPowerW float64
	MaxPowerW float64

	ManualHomeCharge      bool
	VictronControlEnabled bool

	LastVictronLimitW      *float64
	LastVictronLimitA      *float64
	LastVictronCommandAt   *time.Time
	LastVictronCommandNote string

	HasSessionStart bool
	SessionStartWh  float64
	WasHomeCharging bool
}

// FusionOutput holds the computed telemetry and updated session-delta trackers.
type FusionOutput struct {
	Telemetry       BridgeTelemetry
	HasSessionStart bool
	SessionStartWh  float64
	WasHomeCharging bool
}

// FuseTelemetry deterministically combines Car API state, optional meter data,
// and user control state into a BridgeTelemetry snapshot without side effects.
func FuseTelemetry(in FusionInput, estimator PowerEstimator) FusionOutput {
	if estimator == nil {
		estimator = DefaultPowerEstimator{}
	}
	now := in.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}

	t := BridgeTelemetry{
		OperatingState: model.DeviceDiagnosisOperatingStateTypeStandby,
		OperatingLabel: "Standby (Idle)",
		PowerSource:    "none",
		CarProvider:    in.CarProviderID,
		PhasePowersW:   map[string]float64{"a": 0, "b": 0, "c": 0},
		PhaseCurrentsA: map[string]float64{"a": 0, "b": 0, "c": 0},
		PhaseVoltagesV: map[string]float64{"a": 0, "b": 0, "c": 0},
	}

	if in.CarEnabled {
		t.ChargerConnectionStatus = in.CarState.ChargerConnectionStatus
		t.ChargingStatus = in.CarState.ChargingStatus
		t.ChargingType = in.CarState.ChargingType
		if in.CarState.BatteryChargeLevel != nil {
			v := *in.CarState.BatteryChargeLevel
			t.SocPercent = &v
		}
		if in.CarState.TargetSocPercent != nil {
			v := *in.CarState.TargetSocPercent
			t.TargetSocPercent = &v
		}
		if in.CarState.EstimatedChargeMinutes != nil {
			v := *in.CarState.EstimatedChargeMinutes
			t.EstimatedChargeMinutes = &v
		}
		if in.CarState.ChargingCurrentLimitA != nil {
			v := *in.CarState.ChargingCurrentLimitA
			t.ChargingCurrentLimitA = &v
		}
		if in.CarState.ChargingPowerW != nil {
			v := *in.CarState.ChargingPowerW
			t.CarPowerW = &v
		}
		if in.CarState.ElectricRangeKm != nil {
			v := *in.CarState.ElectricRangeKm
			t.ElectricRangeKm = &v
		}
		t.LastVolvoPollAt = in.CarState.LastPollAt
		t.LastVolvoError = in.CarState.LastError
		t.CarPollMode = in.CarState.PollMode
	}

	if in.ShellyEnabled {
		t.TotalEnergyWh = in.ShellyState.TotalEnergyWh
		t.PhaseVoltagesV = copyFloatMap(in.ShellyState.PhaseVoltagesV)
		t.LastShellyPollAt = in.ShellyState.LastPollAt
		t.LastShellyError = in.ShellyState.LastError
	}

	carUsable := in.CarEnabled && isCarDataUsable(in.CarState, now, in.CarActivePollInterval, in.CarIdlePollInterval)
	carPlugged := in.CarEnabled && carUsable && in.CarState.ChargerConnectionStatus == "CONNECTED"
	carCharging := in.CarEnabled && carUsable && in.CarState.ChargingStatus == "CHARGING"
	shellyActivePower := in.ShellyEnabled && in.ShellyState.Available && in.ShellyState.PowerW > in.ShellyActiveThreshold

	switch {
	case !in.CarEnabled && !in.ShellyEnabled:
		t.Mode = "phase1_test"
		t.OperatingState = model.DeviceDiagnosisOperatingStateTypeStandby
		t.OperatingLabel = "Standby (Idle)"

	case !in.CarEnabled && in.ShellyEnabled:
		t.Mode = "shelly_only"
		if shellyActivePower {
			t.HomeChargingActive = true
			t.CarConnected = true
			t.CarCharging = true
			t.OperatingState = model.DeviceDiagnosisOperatingStateTypeNormalOperation
			t.OperatingLabel = "Charging (Shelly Meter)"
		} else {
			t.OperatingState = model.DeviceDiagnosisOperatingStateTypeStandby
			t.OperatingLabel = "Standby"
		}

	case in.CarEnabled && !in.ShellyEnabled:
		t.Mode = "volvo_only"
		t.CarConnected = carPlugged
		t.CarCharging = carCharging
		if in.ManualHomeCharge {
			t.CarConnected = true
			t.PublicChargerIgnored = false
			if !carUsable {
				// No fresh Car API state yet: trust the user's manual Charge toggle
				t.HomeChargingActive = true
				t.CarCharging = true
				t.OperatingState = model.DeviceDiagnosisOperatingStateTypeNormalOperation
				t.OperatingLabel = "Charging (Home Session)"
			} else if carCharging {
				t.HomeChargingActive = true
				t.CarCharging = true
				t.OperatingState = model.DeviceDiagnosisOperatingStateTypeNormalOperation
				t.OperatingLabel = "Charging (Home · Car API)"
			} else {
				// Stay armed at home when paused/idle — an external controller may
				// be pausing charging, so only pressing Off ends the home session.
				t.HomeChargingActive = false
				t.CarCharging = false
				t.OperatingState = model.DeviceDiagnosisOperatingStateTypeStandby
				t.OperatingLabel = "Paused / Waiting (At Home)"
			}
		} else if carCharging {
			t.HomeChargingActive = false
			t.PublicChargerIgnored = true
			t.OperatingState = model.DeviceDiagnosisOperatingStateTypeStandby
			t.OperatingLabel = "Charging Away (Press Charge if Home)"
		} else if carPlugged {
			t.HomeChargingActive = false
			t.OperatingState = model.DeviceDiagnosisOperatingStateTypeStandby
			t.OperatingLabel = "Plugged (Press Charge if Home)"
		} else {
			t.HomeChargingActive = false
			t.OperatingState = model.DeviceDiagnosisOperatingStateTypeStandby
			t.OperatingLabel = "Standby"
		}

	case in.CarEnabled && in.ShellyEnabled:
		t.Mode = "volvo_and_shelly"
		if shellyActivePower {
			t.HomeChargingActive = true
			t.CarConnected = true
			t.CarCharging = true
			t.OperatingState = model.DeviceDiagnosisOperatingStateTypeNormalOperation
			t.OperatingLabel = "Charging (Home)"
		} else if carCharging || (carUsable && in.CarState.ChargingType == "DC") {
			t.PublicChargerIgnored = true
			t.HomeChargingActive = false
			t.CarConnected = false
			t.CarCharging = false
			t.OperatingState = model.DeviceDiagnosisOperatingStateTypeStandby
			t.OperatingLabel = "Standby (Public Charger Ignored)"
		} else if carPlugged {
			t.CarConnected = true
			t.OperatingState = model.DeviceDiagnosisOperatingStateTypeStandby
			t.OperatingLabel = "Standby (Plugged at Home)"
		} else {
			t.OperatingState = model.DeviceDiagnosisOperatingStateTypeStandby
			t.OperatingLabel = "Standby"
		}
	}

	if in.ManualHomeCharge && !shellyActivePower && !in.CarEnabled {
		t.HomeChargingActive = true
		t.CarConnected = true
		t.CarCharging = true
		t.PublicChargerIgnored = false
		t.OperatingState = model.DeviceDiagnosisOperatingStateTypeNormalOperation
		t.OperatingLabel = "Charging (Home Session)"
	}

	est := estimator.EstimateHomePower(PowerEstimateInput{
		SinglePhase:        in.ShellySinglePhase,
		ActivePhases:       in.ActivePhases,
		MinPowerW:          in.MinPowerW,
		MaxPowerW:          in.MaxPowerW,
		HomeChargingActive: t.HomeChargingActive,
		ShellyActivePower:  shellyActivePower,
		ShellyState:        in.ShellyState,
		CarEnabled:         in.CarEnabled,
		CarUsable:          carUsable,
		CarCharging:        t.CarCharging,
		CarState:           in.CarState,
	})
	t.PowerW = est.PowerW
	t.PowerSource = est.Source
	if est.Source != "none" || shellyActivePower || t.HomeChargingActive {
		t.PhasePowersW = est.PhasePowersW
		t.PhaseCurrentsA = est.PhaseCurrentsA
		if !in.ShellyEnabled || shellyActivePower || est.Source != "none" {
			t.PhaseVoltagesV = est.PhaseVoltagesV
		}
	}

	t.ManualHomeCharge = in.ManualHomeCharge
	t.VictronControlEnabled = in.VictronControlEnabled
	if in.LastVictronLimitW != nil {
		v := *in.LastVictronLimitW
		t.LastVictronLimitW = &v
	}
	if in.LastVictronLimitA != nil {
		v := *in.LastVictronLimitA
		t.LastVictronLimitA = &v
	}
	if in.LastVictronCommandAt != nil {
		v := *in.LastVictronCommandAt
		t.LastVictronCommandAt = &v
	}
	t.LastVictronCommandNote = in.LastVictronCommandNote

	hasSessionStart := in.HasSessionStart
	sessionStartWh := in.SessionStartWh
	if in.ShellyEnabled && in.ShellyState.Available {
		if t.HomeChargingActive && !in.WasHomeCharging {
			hasSessionStart = true
			sessionStartWh = in.ShellyState.TotalEnergyWh
		}
		if hasSessionStart {
			delta := in.ShellyState.TotalEnergyWh - sessionStartWh
			if delta > 0 {
				t.SessionEnergyWh = delta
			}
		}
	}

	return FusionOutput{
		Telemetry:       t,
		HasSessionStart: hasSessionStart,
		SessionStartWh:  sessionStartWh,
		WasHomeCharging: t.HomeChargingActive,
	}
}
