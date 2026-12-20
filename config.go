package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	defaultDataDir            = "/data"
	defaultWebPort            = 8099
	defaultEEBUSPort          = 4712
	defaultEEBUSDeviceName    = "PowerFlowCharger"
	defaultEEBUSVendorCode    = "NotBurros"
	defaultEEBUSBrand         = "PowerFlow"
	defaultEEBUSModel         = "DataEVChargerV1"
	defaultEEBUSSerial        = "PFC-000001"
	defaultVolvoTokenURL      = "https://auth.volvocars.com/realms/volvocars/protocol/openid-connect/token"
	defaultVolvoAPIBaseURL      = "https://api.volvocars.com/energy/v2"
	defaultVolvoLocationBaseURL = "https://api.volvocars.com/location/v1"
	defaultHomeDetectionMode    = "manual"
	defaultHomeRadiusMeters     = 150.0
	defaultVolvoPollSeconds   = 20
	defaultTeslaAuthURL       = "https://auth.tesla.com/oauth2/v3/authorize"
	defaultTeslaTokenURL      = "https://fleet-auth.prd.vn.cloud.tesla.com/oauth2/v3/token"
	defaultTeslaRegion        = "eu"
	defaultTeslaPollSeconds   = 60
	defaultShellyPollSeconds  = 10
	defaultShellyThresholdW   = 50.0
	defaultSinglePhaseMinW    = 1380.0
	defaultSinglePhaseMaxW    = 3680.0
	defaultThreePhaseMinW     = 4140.0
	defaultThreePhaseMaxW     = 11000.0
)

type Config struct {
	DataDir  string
	LogLevel LogLevel
	WebPort  int

	// Phase 1: EEBUS Virtual EVSE
	EEBUSPort         int
	EEBUSDeviceName   string
	EEBUSVendorCode   string
	EEBUSBrand        string
	EEBUSModel        string
	EEBUSSerial       string
	EEBUSCountry      string
	EEBUSInterfaces   []string
	EEBUSAutoAccept   bool
	EEBUSMDNSProvider string
	EEBUSMinPowerW    float64
	EEBUSMaxPowerW    float64

	// Home Detection (Manual button vs GPS geofence vs Hybrid)
	HomeDetectionMode string
	HomeLatitude      float64
	HomeLongitude     float64
	HomeHasCoords     bool
	HomeRadiusMeters  float64

	// Car API: Volvo Energy API v2
	EnableVolvo            bool
	VolvoVIN               string
	VolvoAPIKey            string
	VolvoClientID          string
	VolvoClientSecret      string
	VolvoRefreshToken      string
	VolvoAccessToken       string
	VolvoTokenURL          string
	VolvoAPIBaseURL        string
	VolvoLocationAPIBaseURL string
	VolvoPollInterval      time.Duration

	// Car API: Tesla Fleet API
	EnableTesla       bool
	TeslaVIN          string
	TeslaClientID     string
	TeslaClientSecret string
	TeslaRegion       string
	TeslaRefreshToken string
	TeslaAccessToken  string
	TeslaAuthURL      string
	TeslaTokenURL     string
	TeslaAPIBaseURL   string
	TeslaPollInterval time.Duration

	// Phase 3: Shelly Pro 3EM
	EnableShelly          bool
	ShellyIP              string
	ShellySinglePhase     bool
	ShellyPhaseChannel    int
	ShellyActiveThreshold float64
	ShellyPollInterval    time.Duration
	ShellyUsername        string
	ShellyPassword        string
}

type configSource struct {
	options map[string]any
}

func loadOptionsJSON(dataDir string) map[string]any {
	raw, err := os.ReadFile(filepath.Join(dataDir, "options.json"))
	if err != nil {
		return nil
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil
	}
	return parsed
}

func (s configSource) lookupRaw(envKey string) (string, bool) {
	if val, ok := os.LookupEnv(envKey); ok {
		trimmed := strings.TrimSpace(val)
		if trimmed != "" {
			return trimmed, true
		}
	}
	if len(s.options) > 0 {
		for _, candidateKey := range []string{strings.ToLower(envKey), envKey} {
			if raw, exists := s.options[candidateKey]; exists && raw != nil {
				switch v := raw.(type) {
				case string:
					if strings.TrimSpace(v) != "" {
						return strings.TrimSpace(v), true
					}
				case bool:
					return strconv.FormatBool(v), true
				case float64:
					if v == float64(int64(v)) {
						return strconv.FormatInt(int64(v), 10), true
					}
					return strconv.FormatFloat(v, 'f', -1, 64), true
				}
			}
		}
	}
	return "", false
}

func (s configSource) getString(envKey, fallback string) string {
	if val, ok := s.lookupRaw(envKey); ok {
		return val
	}
	return fallback
}

func (s configSource) getBool(envKey string, fallback bool) (bool, error) {
	val, ok := s.lookupRaw(envKey)
	if !ok {
		return fallback, nil
	}
	parsed, err := strconv.ParseBool(val)
	if err != nil {
		return false, fmt.Errorf("invalid boolean for %s=%q: %w", envKey, val, err)
	}
	return parsed, nil
}

func (s configSource) getInt(envKey string, fallback int) (int, error) {
	val, ok := s.lookupRaw(envKey)
	if !ok {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(val)
	if err != nil {
		return 0, fmt.Errorf("invalid integer for %s=%q: %w", envKey, val, err)
	}
	return parsed, nil
}

func (s configSource) getFloat(envKey string, fallback float64) (float64, error) {
	val, ok := s.lookupRaw(envKey)
	if !ok {
		return fallback, nil
	}
	parsed, err := strconv.ParseFloat(val, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid number for %s=%q: %w", envKey, val, err)
	}
	return parsed, nil
}

func LoadConfig() (Config, error) {
	dataDir := strings.TrimSpace(os.Getenv("DATA_DIR"))
	if dataDir == "" {
		dataDir = defaultDataDir
	}

	src := configSource{options: loadOptionsJSON(dataDir)}

	webPort, err := src.getInt("WEB_PORT", defaultWebPort)
	if err != nil {
		return Config{}, err
	}
	eebusPort, err := src.getInt("EEBUS_PORT", defaultEEBUSPort)
	if err != nil {
		return Config{}, err
	}
	eebusAutoAccept, err := src.getBool("EEBUS_AUTO_ACCEPT", true)
	if err != nil {
		return Config{}, err
	}
	enableVolvo, err := src.getBool("ENABLE_VOLVO", false)
	if err != nil {
		return Config{}, err
	}
	volvoPollSec, err := src.getInt("VOLVO_POLL_INTERVAL_SECONDS", defaultVolvoPollSeconds)
	if err != nil {
		return Config{}, err
	}
	homeMode := strings.ToLower(src.getString("HOME_DETECTION_MODE", defaultHomeDetectionMode))
	switch homeMode {
	case "manual", "gps", "hybrid":
	default:
		return Config{}, fmt.Errorf("invalid HOME_DETECTION_MODE=%q (expected manual, gps, or hybrid)", homeMode)
	}
	_, hasHomeLat := src.lookupRaw("HOME_LATITUDE")
	_, hasHomeLon := src.lookupRaw("HOME_LONGITUDE")
	homeLat, err := src.getFloat("HOME_LATITUDE", 0)
	if err != nil {
		return Config{}, err
	}
	homeLon, err := src.getFloat("HOME_LONGITUDE", 0)
	if err != nil {
		return Config{}, err
	}
	homeRadius, err := src.getFloat("HOME_RADIUS_METERS", defaultHomeRadiusMeters)
	if err != nil {
		return Config{}, err
	}
	enableTesla, err := src.getBool("ENABLE_TESLA", false)
	if err != nil {
		return Config{}, err
	}
	teslaPollSec, err := src.getInt("TESLA_POLL_INTERVAL_SECONDS", defaultTeslaPollSeconds)
	if err != nil {
		return Config{}, err
	}
	teslaRegion := strings.ToLower(src.getString("TESLA_REGION", defaultTeslaRegion))
	switch teslaRegion {
	case "eu", "na", "ap", "cn":
	default:
		return Config{}, fmt.Errorf("invalid TESLA_REGION=%q (expected eu, na, ap, or cn)", teslaRegion)
	}
	defaultTeslaBase := teslaAPIBaseForRegion(teslaRegion)
	enableShelly, err := src.getBool("ENABLE_SHELLY", false)
	if err != nil {
		return Config{}, err
	}
	shellySinglePhase, err := src.getBool("SHELLY_SINGLE_PHASE", false)
	if err != nil {
		return Config{}, err
	}
	shellyPhaseChannel, err := src.getInt("SHELLY_PHASE_CHANNEL", 0)
	if err != nil {
		return Config{}, err
	}
	shellyThresholdW, err := src.getFloat("SHELLY_ACTIVE_THRESHOLD_W", defaultShellyThresholdW)
	if err != nil {
		return Config{}, err
	}
	shellyPollSec, err := src.getInt("SHELLY_POLL_INTERVAL_SECONDS", defaultShellyPollSeconds)
	if err != nil {
		return Config{}, err
	}

	defaultMinW := defaultThreePhaseMinW
	defaultMaxW := defaultThreePhaseMaxW
	if shellySinglePhase {
		defaultMinW = defaultSinglePhaseMinW
		defaultMaxW = defaultSinglePhaseMaxW
	}
	minPowerW, err := src.getFloat("EEBUS_MIN_POWER_W", defaultMinW)
	if err != nil {
		return Config{}, err
	}
	maxPowerW, err := src.getFloat("EEBUS_MAX_POWER_W", defaultMaxW)
	if err != nil {
		return Config{}, err
	}

	var ifaces []string
	if rawIfaces := src.getString("EEBUS_INTERFACES", ""); rawIfaces != "" {
		for _, part := range strings.Split(rawIfaces, ",") {
			if p := strings.TrimSpace(part); p != "" {
				ifaces = append(ifaces, p)
			}
		}
	}

	mdnsProvider := strings.ToLower(src.getString("EEBUS_MDNS_PROVIDER", "zeroconf"))
	switch mdnsProvider {
	case "zeroconf", "avahi", "all":
	default:
		return Config{}, fmt.Errorf("invalid EEBUS_MDNS_PROVIDER=%q (expected zeroconf, avahi, or all)", mdnsProvider)
	}

	eebusDeviceName := src.getString("EEBUS_DEVICE_NAME", defaultEEBUSDeviceName)

	cfg := Config{
		DataDir:               dataDir,
		LogLevel:              ParseLogLevel(src.getString("LOG_LEVEL", "INFO")),
		WebPort:               webPort,
		EEBUSPort:             eebusPort,
		EEBUSDeviceName:       eebusDeviceName,
		EEBUSVendorCode:       src.getString("EEBUS_VENDOR_CODE", defaultEEBUSVendorCode),
		EEBUSBrand:            src.getString("EEBUS_BRAND", defaultEEBUSBrand),
		EEBUSModel:            src.getString("EEBUS_MODEL", defaultEEBUSModel),
		EEBUSSerial:           src.getString("EEBUS_SERIAL", defaultEEBUSSerial),
		EEBUSCountry:          src.getString("EEBUS_COUNTRY", "NL"),
		EEBUSInterfaces:       ifaces,
		EEBUSAutoAccept:       eebusAutoAccept,
		EEBUSMDNSProvider:     mdnsProvider,
		EEBUSMinPowerW:        minPowerW,
		EEBUSMaxPowerW:        maxPowerW,
		HomeDetectionMode:       homeMode,
		HomeLatitude:            homeLat,
		HomeLongitude:           homeLon,
		HomeHasCoords:           hasHomeLat && hasHomeLon && !(homeLat == 0 && homeLon == 0),
		HomeRadiusMeters:        homeRadius,
		EnableVolvo:             enableVolvo,
		VolvoVIN:                strings.ToUpper(src.getString("VOLVO_VIN", "")),
		VolvoAPIKey:             src.getString("VOLVO_API_KEY", ""),
		VolvoClientID:           src.getString("VOLVO_CLIENT_ID", ""),
		VolvoClientSecret:       src.getString("VOLVO_CLIENT_SECRET", ""),
		VolvoRefreshToken:       src.getString("VOLVO_REFRESH_TOKEN", ""),
		VolvoAccessToken:        src.getString("VOLVO_ACCESS_TOKEN", ""),
		VolvoTokenURL:           src.getString("VOLVO_TOKEN_URL", defaultVolvoTokenURL),
		VolvoAPIBaseURL:         strings.TrimRight(src.getString("VOLVO_API_BASE_URL", defaultVolvoAPIBaseURL), "/"),
		VolvoLocationAPIBaseURL: strings.TrimRight(src.getString("VOLVO_LOCATION_API_BASE_URL", defaultVolvoLocationBaseURL), "/"),
		VolvoPollInterval:       time.Duration(volvoPollSec) * time.Second,
		EnableTesla:           enableTesla,
		TeslaVIN:              strings.ToUpper(src.getString("TESLA_VIN", "")),
		TeslaClientID:         src.getString("TESLA_CLIENT_ID", ""),
		TeslaClientSecret:     src.getString("TESLA_CLIENT_SECRET", ""),
		TeslaRegion:           teslaRegion,
		TeslaRefreshToken:     src.getString("TESLA_REFRESH_TOKEN", ""),
		TeslaAccessToken:      src.getString("TESLA_ACCESS_TOKEN", ""),
		TeslaAuthURL:          src.getString("TESLA_AUTH_URL", defaultTeslaAuthURL),
		TeslaTokenURL:         src.getString("TESLA_TOKEN_URL", defaultTeslaTokenURL),
		TeslaAPIBaseURL:       strings.TrimRight(src.getString("TESLA_API_BASE_URL", defaultTeslaBase), "/"),
		TeslaPollInterval:     time.Duration(teslaPollSec) * time.Second,
		EnableShelly:          enableShelly,
		ShellyIP:              src.getString("SHELLY_IP", ""),
		ShellySinglePhase:     shellySinglePhase,
		ShellyPhaseChannel:    shellyPhaseChannel,
		ShellyActiveThreshold: shellyThresholdW,
		ShellyPollInterval:    time.Duration(shellyPollSec) * time.Second,
		ShellyUsername:        src.getString("SHELLY_USERNAME", ""),
		ShellyPassword:        src.getString("SHELLY_PASSWORD", ""),
	}

	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (c Config) Validate() error {
	trimmedDeviceName := strings.TrimSpace(c.EEBUSDeviceName)
	if trimmedDeviceName == "" || len(trimmedDeviceName) > 63 {
		return fmt.Errorf("EEBUS_DEVICE_NAME must be 1..63 bytes, got %d", len(trimmedDeviceName))
	}
	if c.WebPort < 1 || c.WebPort > 65535 {
		return fmt.Errorf("WEB_PORT must be between 1 and 65535, got %d", c.WebPort)
	}
	if c.EEBUSPort < 1 || c.EEBUSPort > 65535 {
		return fmt.Errorf("EEBUS_PORT must be between 1 and 65535, got %d", c.EEBUSPort)
	}
	if c.EEBUSPort == c.WebPort {
		return fmt.Errorf("EEBUS_PORT and WEB_PORT cannot be identical (%d)", c.EEBUSPort)
	}
	if c.ShellyPhaseChannel < 0 || c.ShellyPhaseChannel > 2 {
		return fmt.Errorf("SHELLY_PHASE_CHANNEL must be 0, 1, or 2, got %d", c.ShellyPhaseChannel)
	}
	if c.VolvoPollInterval < time.Second {
		return fmt.Errorf("VOLVO_POLL_INTERVAL_SECONDS must be >= 1")
	}
	if c.TeslaPollInterval < time.Second {
		return fmt.Errorf("TESLA_POLL_INTERVAL_SECONDS must be >= 1")
	}
	if c.HomeLatitude < -90 || c.HomeLatitude > 90 {
		return fmt.Errorf("HOME_LATITUDE must be between -90 and 90, got %v", c.HomeLatitude)
	}
	if c.HomeLongitude < -180 || c.HomeLongitude > 180 {
		return fmt.Errorf("HOME_LONGITUDE must be between -180 and 180, got %v", c.HomeLongitude)
	}
	if c.HomeRadiusMeters < 10 || c.HomeRadiusMeters > 5000 {
		return fmt.Errorf("HOME_RADIUS_METERS must be between 10 and 5000, got %v", c.HomeRadiusMeters)
	}
	if c.ShellyPollInterval < time.Second {
		return fmt.Errorf("SHELLY_POLL_INTERVAL_SECONDS must be >= 1")
	}
	if c.ShellyActiveThreshold < 0 {
		return fmt.Errorf("SHELLY_ACTIVE_THRESHOLD_W must be >= 0")
	}
	return nil
}

func (c Config) VolvoTokenFile() string {
	return filepath.Join(c.DataDir, "volvo_token.json")
}

func (c Config) TeslaTokenFile() string {
	return filepath.Join(c.DataDir, "tesla_token.json")
}

func teslaAPIBaseForRegion(region string) string {
	switch strings.ToLower(strings.TrimSpace(region)) {
	case "na":
		return "https://fleet-api.prd.na.vn.cloud.tesla.com"
	case "ap":
		return "https://fleet-api.prd.ap.vn.cloud.tesla.com"
	case "cn":
		return "https://fleet-api.prd.cn.vn.cloud.tesla.cn"
	default:
		return "https://fleet-api.prd.eu.vn.cloud.tesla.com"
	}
}

func (c Config) TeslaConfigured() (bool, string) {
	if !c.EnableTesla {
		return false, "disabled (ENABLE_TESLA=false)"
	}
	var missing []string
	if c.TeslaVIN == "" {
		missing = append(missing, "TESLA_VIN")
	}
	_, tokenFileErr := os.Stat(c.TeslaTokenFile())
	hasTokenFile := tokenFileErr == nil
	hasRefreshAuth := (c.TeslaRefreshToken != "" || hasTokenFile) && c.TeslaClientID != "" && c.TeslaClientSecret != ""
	hasDirectToken := c.TeslaAccessToken != ""
	if !hasRefreshAuth && !hasDirectToken {
		missing = append(missing, "TESLA_REFRESH_TOKEN+TESLA_CLIENT_ID+TESLA_CLIENT_SECRET (or TESLA_ACCESS_TOKEN)")
	}
	if len(missing) > 0 {
		return false, "missing " + strings.Join(missing, ", ")
	}
	return true, "configured"
}

func (c Config) VolvoConfigured() (bool, string) {
	if !c.EnableVolvo {
		return false, "disabled (ENABLE_VOLVO=false)"
	}
	var missing []string
	if c.VolvoVIN == "" {
		missing = append(missing, "VOLVO_VIN")
	}
	if c.VolvoAPIKey == "" {
		missing = append(missing, "VOLVO_API_KEY")
	}

	_, tokenFileErr := os.Stat(c.VolvoTokenFile())
	hasTokenFile := tokenFileErr == nil
	hasRefreshAuth := (c.VolvoRefreshToken != "" || hasTokenFile) && c.VolvoClientID != "" && c.VolvoClientSecret != ""
	hasDirectToken := c.VolvoAccessToken != ""

	if !hasRefreshAuth && !hasDirectToken {
		missing = append(missing, "VOLVO_REFRESH_TOKEN+VOLVO_CLIENT_ID+VOLVO_CLIENT_SECRET (or VOLVO_ACCESS_TOKEN)")
	}
	if len(missing) > 0 {
		return false, "missing " + strings.Join(missing, ", ")
	}
	return true, "configured"
}

func (c Config) ShellyConfigured() (bool, string) {
	if !c.EnableShelly {
		return false, "disabled (ENABLE_SHELLY=false)"
	}
	if c.ShellyIP == "" {
		return false, "missing SHELLY_IP"
	}
	return true, "configured"
}
