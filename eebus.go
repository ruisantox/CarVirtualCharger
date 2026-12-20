package main

import (
	"crypto/ecdsa"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	eebusapi "github.com/enbility/eebus-go/api"
	"github.com/enbility/eebus-go/features/server"
	"github.com/enbility/eebus-go/service"
	ucapi "github.com/enbility/eebus-go/usecases/api"
	"github.com/enbility/eebus-go/usecases/mu/mpc"
	shipapi "github.com/enbility/ship-go/api"
	"github.com/enbility/ship-go/cert"
	"github.com/enbility/ship-go/mdns"
	spineapi "github.com/enbility/spine-go/api"
	"github.com/enbility/spine-go/model"
	"github.com/enbility/spine-go/spine"
	"github.com/enbility/spine-go/util"
)

const (
	eebusCertFilename         = "eebus-cert.pem"
	eebusKeyFilename          = "eebus-key.pem"
	eebusTrustedPeersFilename = "eebus-trusted-peers.json"
)

type PeerInfo struct {
	SKI       string `json:"ski"`
	ShipID    string `json:"ship_id"`
	State     string `json:"state"`
	Connected bool   `json:"connected"`
	Trusted   bool   `json:"trusted"`
}

type DiscoveredService struct {
	Name  string `json:"name"`
	SKI   string `json:"ski"`
	Brand string `json:"brand"`
	Model string `json:"model"`
	Type  string `json:"type"`
}

type EEBUSBridge struct {
	cfg    Config
	logger *RingLogger
	state  *AppState

	svc             *service.Service
	ski             string
	shipID          string
	mdnsServiceName string

	mu            sync.Mutex
	trustedPeers  map[string]shipapi.ServiceIdentity
	connectedSKIs map[string]bool
	peersFile     string

	evseDiagnosis *server.DeviceDiagnosis
	ucMPC         *mpc.MPC

	evDiagnosis         *server.DeviceDiagnosis
	evMeasurement       *server.Measurement
	evEC                *server.ElectricalConnection
	evECID              *model.ElectricalConnectionIdType
	evPowerLimitParamID *model.ElectricalConnectionParameterIdType
	evEntity            *spine.EntityLocal
	lastEVConnected     *bool
	onLimitCommand      func(limitW *float64, limitA *float64, active bool)

	evPowerIDs   map[model.ElectricalConnectionPhaseNameType]*model.MeasurementIdType
	evCurrentIDs map[model.ElectricalConnectionPhaseNameType]*model.MeasurementIdType
	evEnergyID   *model.MeasurementIdType
	evSocID      *model.MeasurementIdType
}

var _ eebusapi.ServiceReaderInterface = (*EEBUSBridge)(nil)

func FormatSKI(ski string) string {
	clean := strings.ReplaceAll(strings.TrimSpace(ski), " ", "")
	if len(clean) <= 4 {
		return clean
	}
	var groups []string
	for i := 0; i < len(clean); i += 4 {
		end := i + 4
		if end > len(clean) {
			end = len(clean)
		}
		groups = append(groups, clean[i:end])
	}
	return strings.Join(groups, " ")
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmpPath := path + ".tmp"
	if err := os.WriteFile(tmpPath, data, perm); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

func loadOrCreateEEBUSCertificate(
	dataDir, vendor, brand, country, commonName string,
	logger *RingLogger,
) (tls.Certificate, string, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return tls.Certificate{}, "", fmt.Errorf("create data directory %s: %w", dataDir, err)
	}

	certPath := filepath.Join(dataDir, eebusCertFilename)
	keyPath := filepath.Join(dataDir, eebusKeyFilename)

	_, certErr := os.Stat(certPath)
	_, keyErr := os.Stat(keyPath)

	if certErr == nil && keyErr == nil {
		tlsCert, err := tls.LoadX509KeyPair(certPath, keyPath)
		if err != nil {
			return tls.Certificate{}, "", fmt.Errorf("load persisted EEBUS certificate/key: %w", err)
		}
		if len(tlsCert.Certificate) == 0 {
			return tls.Certificate{}, "", errors.New("persisted EEBUS certificate chain is empty")
		}
		leaf, err := x509.ParseCertificate(tlsCert.Certificate[0])
		if err != nil {
			return tls.Certificate{}, "", fmt.Errorf("parse persisted EEBUS certificate: %w", err)
		}
		ski, err := cert.SkiFromCertificate(leaf)
		if err != nil {
			return tls.Certificate{}, "", fmt.Errorf("extract SKI from persisted certificate: %w", err)
		}
		tlsCert.SupportedSignatureAlgorithms = []tls.SignatureScheme{tls.ECDSAWithP256AndSHA256}
		logger.Infof("eebus", "Loaded persisted ECDSA P-256 certificate (SKI: %s)", ski)
		return tlsCert, ski, nil
	}

	if (certErr == nil) != (keyErr == nil) {
		logger.Warnf("eebus", "Found incomplete certificate/key pair in %s; generating fresh ECDSA P-256 pair", dataDir)
	}

	tlsCert, err := cert.CreateCertificate(vendor, brand, country, commonName)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("create ECDSA P-256 EEBUS certificate: %w", err)
	}

	leaf, err := x509.ParseCertificate(tlsCert.Certificate[0])
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("parse generated EEBUS certificate: %w", err)
	}
	ski, err := cert.SkiFromCertificate(leaf)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("extract SKI from generated certificate: %w", err)
	}

	ecKey, ok := tlsCert.PrivateKey.(*ecdsa.PrivateKey)
	if !ok {
		return tls.Certificate{}, "", errors.New("generated private key is not ECDSA")
	}
	keyDER, err := x509.MarshalECPrivateKey(ecKey)
	if err != nil {
		return tls.Certificate{}, "", fmt.Errorf("marshal EC private key: %w", err)
	}

	certPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "CERTIFICATE",
		Bytes: tlsCert.Certificate[0],
	})
	keyPEM := pem.EncodeToMemory(&pem.Block{
		Type:  "EC PRIVATE KEY",
		Bytes: keyDER,
	})

	if err := writeFileAtomic(certPath, certPEM, 0o644); err != nil {
		return tls.Certificate{}, "", fmt.Errorf("persist certificate %s: %w", certPath, err)
	}
	if err := writeFileAtomic(keyPath, keyPEM, 0o600); err != nil {
		return tls.Certificate{}, "", fmt.Errorf("persist private key %s: %w", keyPath, err)
	}

	logger.Infof("eebus", "Generated and persisted new ECDSA P-256 certificate (SKI: %s)", ski)
	return tlsCert, ski, nil
}

func loadTrustedPeers(path string) (map[string]shipapi.ServiceIdentity, error) {
	peers := make(map[string]shipapi.ServiceIdentity)
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return peers, nil
		}
		return peers, err
	}
	var list []shipapi.ServiceIdentity
	if err := json.Unmarshal(raw, &list); err != nil {
		return peers, err
	}
	for _, item := range list {
		if item.SKI != "" {
			peers[strings.ToLower(item.SKI)] = item
		}
	}
	return peers, nil
}

func saveTrustedPeers(path string, peers map[string]shipapi.ServiceIdentity) error {
	list := make([]shipapi.ServiceIdentity, 0, len(peers))
	for _, item := range peers {
		list = append(list, item)
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].SKI < list[j].SKI
	})
	encoded, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, encoded, 0o600)
}

func NewEEBUSBridge(cfg Config, logger *RingLogger, state *AppState) (*EEBUSBridge, error) {
	commonName := fmt.Sprintf("%s-%s", cfg.EEBUSModel, cfg.EEBUSSerial)
	tlsCert, ski, err := loadOrCreateEEBUSCertificate(
		cfg.DataDir,
		cfg.EEBUSVendorCode,
		cfg.EEBUSBrand,
		cfg.EEBUSCountry,
		commonName,
		logger,
	)
	if err != nil {
		return nil, err
	}

	peersFile := filepath.Join(cfg.DataDir, eebusTrustedPeersFilename)
	trustedPeers, err := loadTrustedPeers(peersFile)
	if err != nil {
		logger.Warnf("eebus", "Failed to load trusted peers from %s: %v", peersFile, err)
		trustedPeers = make(map[string]shipapi.ServiceIdentity)
	}

	eebusCfg, err := eebusapi.NewConfiguration(
		cfg.EEBUSVendorCode,
		cfg.EEBUSBrand,
		cfg.EEBUSModel,
		cfg.EEBUSSerial,
		[]shipapi.DeviceCategoryType{shipapi.DeviceCategoryTypeEMobility},
		model.DeviceTypeTypeChargingStation,
		[]model.EntityTypeType{model.EntityTypeTypeEVSE},
		cfg.EEBUSPort,
		tlsCert,
		4*time.Second,
		nil,
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("create EEBUS configuration: %w", err)
	}

	deviceName := strings.TrimSpace(cfg.EEBUSDeviceName)
	if deviceName == "" {
		deviceName = strings.TrimSpace(cfg.EEBUSModel)
	}
	if deviceName == "" {
		deviceName = defaultEEBUSDeviceName
	}

	shipIdent := strings.ReplaceAll(fmt.Sprintf("%s-%s-%s", cfg.EEBUSBrand, cfg.EEBUSModel, cfg.EEBUSSerial), " ", "-")
	eebusCfg.SetAlternateIdentifier(shipIdent)
	eebusCfg.SetAlternateMdnsServiceName(deviceName)
	if len(cfg.EEBUSInterfaces) > 0 {
		eebusCfg.SetInterfaces(cfg.EEBUSInterfaces)
	}

	switch cfg.EEBUSMDNSProvider {
	case "avahi":
		eebusCfg.SetMdnsProviderSelection(mdns.MdnsProviderSelectionAvahiOnly)
	case "all":
		eebusCfg.SetMdnsProviderSelection(mdns.MdnsProviderSelectionAll)
	default:
		eebusCfg.SetMdnsProviderSelection(mdns.MdnsProviderSelectionGoZeroConfOnly)
	}

	bridge := &EEBUSBridge{
		cfg:             cfg,
		logger:          logger,
		state:           state,
		ski:             ski,
		shipID:          eebusCfg.Identifier(),
		mdnsServiceName: eebusCfg.MdnsServiceName(),
		trustedPeers:    trustedPeers,
		connectedSKIs:   make(map[string]bool),
		peersFile:       peersFile,
		evPowerIDs:      make(map[model.ElectricalConnectionPhaseNameType]*model.MeasurementIdType),
		evCurrentIDs:    make(map[model.ElectricalConnectionPhaseNameType]*model.MeasurementIdType),
	}

	svc := service.NewService(eebusCfg, bridge)
	svc.SetLogging(NewEEBUSLogger(logger))
	if err := svc.Setup(); err != nil {
		return nil, fmt.Errorf("setup EEBUS service: %w", err)
	}
	bridge.svc = svc

	if err := bridge.setupEVSEEntity(); err != nil {
		return nil, fmt.Errorf("setup EVSE entity: %w", err)
	}
	if err := bridge.setupEVEntity(); err != nil {
		return nil, fmt.Errorf("setup EV entity: %w", err)
	}

	svc.SetAutoAccept(cfg.EEBUSAutoAccept)
	svc.UserIsAbleToApproveOrCancelPairingRequests(true)

	for _, peer := range trustedPeers {
		svc.RegisterRemoteService(peer)
		logger.Infof("eebus", "Restored trusted EEBUS peer: %s", peer.String())
	}

	bridge.syncPeerStateLocked()
	return bridge, nil
}

func (b *EEBUSBridge) SKI() string {
	return b.ski
}

func (b *EEBUSBridge) ShipID() string {
	return b.shipID
}

func (b *EEBUSBridge) DeviceName() string {
	return b.mdnsServiceName
}

func (b *EEBUSBridge) MDNSServiceName() string {
	return b.mdnsServiceName
}

// SetLimitCommandHandler registers a callback invoked when Victron GX sends an
// EEBUS load control limit command. Never block or acquire EEBUSBridge.mu inside.
func (b *EEBUSBridge) SetLimitCommandHandler(fn func(limitW *float64, limitA *float64, active bool)) {
	b.mu.Lock()
	b.onLimitCommand = fn
	b.mu.Unlock()
}

// PairRemoteService initiates an outbound SHIP pairing/connection attempt to a
// remote EEBUS peer identified by its SKI. Never hold b.mu when calling the hub.
func (b *EEBUSBridge) PairRemoteService(ski, name string) error {
	normalized := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(ski), " ", ""))
	if normalized == "" {
		return errors.New("SKI is required")
	}
	if b.svc == nil {
		return errors.New("EEBUS service is not initialized")
	}

	// Do not pass the mDNS service name as ShipID — peers like Victron GX use
	// a different SHIP accessMethods id (e.g. "VE-GX-..."), which would fail
	// ship-go's strict SHIP ID check. Clear any stale cached entry first.
	b.mu.Lock()
	existing, hadCached := b.trustedPeers[normalized]
	if hadCached {
		delete(b.trustedPeers, normalized)
		_ = saveTrustedPeers(b.peersFile, b.trustedPeers)
	}
	b.mu.Unlock()

	if hadCached {
		b.svc.UnregisterRemoteService(existing)
	}

	identity := shipapi.NewServiceIdentity(normalized, "", "")
	b.logger.Infof("eebus", "Initiating outbound SHIP pairing/connection to SKI %s (%s)", normalized, strings.TrimSpace(name))
	b.svc.RegisterRemoteService(identity)
	return nil
}

func (b *EEBUSBridge) Start() error {
	if err := b.svc.Start(); err != nil {
		return err
	}
	b.logger.Infof("eebus", "EEBUS virtual EVSE started (Device Name: %s, Brand: %s, Model: %s, SKI: %s, SHIP ID: %s, Port: %d, mDNS: %s)",
		b.mdnsServiceName, b.cfg.EEBUSBrand, b.cfg.EEBUSModel, b.ski, b.shipID, b.cfg.EEBUSPort, b.cfg.EEBUSMDNSProvider)
	return nil
}

func (b *EEBUSBridge) Shutdown() {
	if b.svc != nil && b.svc.IsRunning() {
		b.logger.Infof("eebus", "Shutting down EEBUS service and unannouncing mDNS")
		b.svc.Shutdown()
	}
}

func (b *EEBUSBridge) activePhases() []model.ElectricalConnectionPhaseNameType {
	if b.cfg.ShellySinglePhase {
		return []model.ElectricalConnectionPhaseNameType{model.ElectricalConnectionPhaseNameTypeA}
	}
	return []model.ElectricalConnectionPhaseNameType{
		model.ElectricalConnectionPhaseNameTypeA,
		model.ElectricalConnectionPhaseNameTypeB,
		model.ElectricalConnectionPhaseNameTypeC,
	}
}

func (b *EEBUSBridge) powerSourceType() model.PowerSourceType {
	if b.cfg.ShellySinglePhase {
		return model.PowerSourceTypeMainssinglephase
	}
	return model.PowerSourceTypeMains3Phase
}

func (b *EEBUSBridge) setupEVSEEntity() error {
	evseEntity := b.svc.LocalDevice().EntityForType(model.EntityTypeTypeEVSE)
	if evseEntity == nil {
		return errors.New("local EVSE entity not created by service setup")
	}

	// DeviceClassification server feature (EVSECC Scenario 1)
	dcFeature := evseEntity.GetOrAddFeature(model.FeatureTypeTypeDeviceClassification, model.RoleTypeServer)
	if dcFeature == nil {
		return errors.New("could not add DeviceClassification server feature to EVSE")
	}
	dcFeature.AddFunctionType(model.FunctionTypeDeviceClassificationManufacturerData, true, false)
	dcFeature.SetData(model.FunctionTypeDeviceClassificationManufacturerData, &model.DeviceClassificationManufacturerDataType{
		DeviceName:                     util.Ptr(model.DeviceClassificationStringType(b.mdnsServiceName)),
		DeviceCode:                     util.Ptr(model.DeviceClassificationStringType(b.cfg.EEBUSModel)),
		SerialNumber:                   util.Ptr(model.DeviceClassificationStringType(b.cfg.EEBUSSerial)),
		SoftwareRevision:               util.Ptr(model.DeviceClassificationStringType(appVersion)),
		VendorName:                     util.Ptr(model.DeviceClassificationStringType(b.cfg.EEBUSBrand)),
		VendorCode:                     util.Ptr(model.DeviceClassificationStringType(b.cfg.EEBUSVendorCode)),
		BrandName:                      util.Ptr(model.DeviceClassificationStringType(b.cfg.EEBUSBrand)),
		PowerSource:                    util.Ptr(b.powerSourceType()),
		ManufacturerNodeIdentification: util.Ptr(model.DeviceClassificationStringType(b.shipID)),
		ManufacturerLabel:              util.Ptr(model.LabelType(b.mdnsServiceName)),
		ManufacturerDescription:        util.Ptr(model.DescriptionType(fmt.Sprintf("%s — Virtual EEBUS EVSE Bridge", b.mdnsServiceName))),
	})

	// DeviceDiagnosis server feature (EVSECC Scenario 2)
	ddFeature := evseEntity.GetOrAddFeature(model.FeatureTypeTypeDeviceDiagnosis, model.RoleTypeServer)
	if ddFeature == nil {
		return errors.New("could not add DeviceDiagnosis server feature to EVSE")
	}
	ddFeature.AddFunctionType(model.FunctionTypeDeviceDiagnosisStateData, true, false)
	ddFeature.AddFunctionType(model.FunctionTypeDeviceDiagnosisHeartbeatData, true, false)

	diagServer, err := server.NewDeviceDiagnosis(evseEntity)
	if err != nil {
		return err
	}
	diagServer.SetLocalOperatingState(model.DeviceDiagnosisOperatingStateTypeStandby)
	b.evseDiagnosis = diagServer

	// Advertise EVSECC use case support on EVSE entity
	evseEntity.AddUseCaseSupport(
		model.UseCaseActorTypeEVSE,
		model.UseCaseNameTypeEVSECommissioningAndConfiguration,
		"1.0.1",
		"release",
		true,
		[]model.UseCaseScenarioSupportType{1, 2},
	)

	// MPC (Monitoring of Power Consumption) use case on EVSE entity
	connectedPhases := model.ElectricalConnectionPhaseNameTypeAbc
	if b.cfg.ShellySinglePhase {
		connectedPhases = model.ElectricalConnectionPhaseNameTypeA
	}

	powerSources := mpc.PhaseMeasurementSourceMap{}
	currentSources := mpc.PhaseMeasurementSourceMap{}
	voltageSources := mpc.PhaseMeasurementSourceMap{}
	for _, phase := range b.activePhases() {
		powerSources[phase] = util.Ptr(model.MeasurementValueSourceTypeMeasuredValue)
		currentSources[phase] = util.Ptr(model.MeasurementValueSourceTypeMeasuredValue)
		voltageSources[phase] = util.Ptr(model.MeasurementValueSourceTypeMeasuredValue)
	}

	ucMPC, err := mpc.NewMPC(
		evseEntity,
		nil,
		&mpc.MonitorPowerConfig{
			ConnectedPhases:     connectedPhases,
			ValueSourceTotal:    util.Ptr(model.MeasurementValueSourceTypeMeasuredValue),
			ValueSourcePerPhase: powerSources,
		},
		&mpc.MonitorEnergyConfig{
			ValueSourceConsumption: util.Ptr(model.MeasurementValueSourceTypeMeasuredValue),
		},
		&mpc.MonitorCurrentConfig{
			ValueSourcePerPhase: currentSources,
		},
		&mpc.MonitorVoltageConfig{
			ValueSourcePerPhase: voltageSources,
		},
		nil,
	)
	if err != nil {
		return fmt.Errorf("create MPC usecase: %w", err)
	}
	if err := b.svc.AddUseCase(ucMPC); err != nil {
		return fmt.Errorf("register MPC usecase: %w", err)
	}
	b.ucMPC = ucMPC

	now := time.Now().UTC()
	initUpdates := []ucapi.UpdateMeasurementData{
		b.ucMPC.UpdateDataPowerTotal(0, &now, nil),
		b.ucMPC.UpdateDataEnergyConsumed(0, &now, nil, nil, nil),
	}
	if b.cfg.ShellySinglePhase {
		initUpdates = append(initUpdates,
			b.ucMPC.UpdateDataPowerPhaseA(0, &now, nil),
			b.ucMPC.UpdateDataCurrentPhaseA(0, &now, nil),
			b.ucMPC.UpdateDataVoltagePhaseA(0, &now, nil),
		)
	} else {
		initUpdates = append(initUpdates,
			b.ucMPC.UpdateDataPowerPhaseA(0, &now, nil),
			b.ucMPC.UpdateDataPowerPhaseB(0, &now, nil),
			b.ucMPC.UpdateDataPowerPhaseC(0, &now, nil),
			b.ucMPC.UpdateDataCurrentPhaseA(0, &now, nil),
			b.ucMPC.UpdateDataCurrentPhaseB(0, &now, nil),
			b.ucMPC.UpdateDataCurrentPhaseC(0, &now, nil),
			b.ucMPC.UpdateDataVoltagePhaseA(0, &now, nil),
			b.ucMPC.UpdateDataVoltagePhaseB(0, &now, nil),
			b.ucMPC.UpdateDataVoltagePhaseC(0, &now, nil),
		)
	}
	if err := b.ucMPC.Update(initUpdates...); err != nil {
		return fmt.Errorf("initialize MPC telemetry: %w", err)
	}

	return nil
}

func (b *EEBUSBridge) setupEVEntity() error {
	evEntity := spine.NewEntityLocal(
		b.svc.LocalDevice(),
		model.EntityTypeTypeEV,
		[]model.AddressEntityType{1, 1},
		4*time.Second,
	)

	// 1. DeviceClassification server (EVCC Scenario 5)
	dcFeature := evEntity.GetOrAddFeature(model.FeatureTypeTypeDeviceClassification, model.RoleTypeServer)
	if dcFeature == nil {
		return errors.New("could not add DeviceClassification server feature to EV")
	}
	dcFeature.AddFunctionType(model.FunctionTypeDeviceClassificationManufacturerData, true, false)
	evName := "Virtual EV"
	if b.cfg.VolvoVIN != "" {
		evName = "Volvo " + b.cfg.VolvoVIN
	}
	dcFeature.SetData(model.FunctionTypeDeviceClassificationManufacturerData, &model.DeviceClassificationManufacturerDataType{
		DeviceName:   util.Ptr(model.DeviceClassificationStringType(evName)),
		SerialNumber: util.Ptr(model.DeviceClassificationStringType(b.cfg.EEBUSSerial)),
		BrandName:    util.Ptr(model.DeviceClassificationStringType("Volvo")),
		VendorName:   util.Ptr(model.DeviceClassificationStringType(b.cfg.EEBUSBrand)),
		PowerSource:  util.Ptr(b.powerSourceType()),
	})

	// 2. DeviceDiagnosis server (EVCC Scenario 7)
	ddFeature := evEntity.GetOrAddFeature(model.FeatureTypeTypeDeviceDiagnosis, model.RoleTypeServer)
	if ddFeature == nil {
		return errors.New("could not add DeviceDiagnosis server feature to EV")
	}
	ddFeature.AddFunctionType(model.FunctionTypeDeviceDiagnosisStateData, true, false)
	ddFeature.AddFunctionType(model.FunctionTypeDeviceDiagnosisHeartbeatData, true, false)

	evDiag, err := server.NewDeviceDiagnosis(evEntity)
	if err != nil {
		return err
	}
	evDiag.SetLocalOperatingState(model.DeviceDiagnosisOperatingStateTypeStandby)
	b.evDiagnosis = evDiag

	// 3. DeviceConfiguration server (EVCC Scenarios 2 & 3)
	dcfgFeature := evEntity.GetOrAddFeature(model.FeatureTypeTypeDeviceConfiguration, model.RoleTypeServer)
	if dcfgFeature == nil {
		return errors.New("could not add DeviceConfiguration server feature to EV")
	}
	dcfgFeature.AddFunctionType(model.FunctionTypeDeviceConfigurationKeyValueDescriptionListData, true, false)
	dcfgFeature.AddFunctionType(model.FunctionTypeDeviceConfigurationKeyValueListData, true, false)

	evConfig, err := server.NewDeviceConfiguration(evEntity)
	if err != nil {
		return err
	}
	commKeyID := evConfig.AddKeyValueDescription(model.DeviceConfigurationKeyValueDescriptionDataType{
		KeyName:   util.Ptr(model.DeviceConfigurationKeyNameTypeCommunicationsStandard),
		ValueType: util.Ptr(model.DeviceConfigurationKeyValueTypeTypeString),
	})
	if commKeyID == nil {
		return errors.New("could not add EV communicationsStandard description")
	}
	if err := evConfig.UpdateKeyValueDataForKeyId(model.DeviceConfigurationKeyValueDataType{
		Value: &model.DeviceConfigurationKeyValueValueType{
			String: util.Ptr(model.DeviceConfigurationKeyValueStringType("iso15118-2ed2")),
		},
	}, nil, *commKeyID); err != nil {
		return err
	}

	asymKeyID := evConfig.AddKeyValueDescription(model.DeviceConfigurationKeyValueDescriptionDataType{
		KeyName:   util.Ptr(model.DeviceConfigurationKeyNameTypeAsymmetricChargingSupported),
		ValueType: util.Ptr(model.DeviceConfigurationKeyValueTypeTypeBoolean),
	})
	if asymKeyID == nil {
		return errors.New("could not add EV asymmetricChargingSupported description")
	}
	if err := evConfig.UpdateKeyValueDataForKeyId(model.DeviceConfigurationKeyValueDataType{
		Value: &model.DeviceConfigurationKeyValueValueType{
			Boolean: util.Ptr(false),
		},
	}, nil, *asymKeyID); err != nil {
		return err
	}

	// 4. Identification server (EVCC Scenario 4)
	idFeature := evEntity.GetOrAddFeature(model.FeatureTypeTypeIdentification, model.RoleTypeServer)
	if idFeature == nil {
		return errors.New("could not add Identification server feature to EV")
	}
	idFeature.AddFunctionType(model.FunctionTypeIdentificationListData, true, false)
	identValue := b.cfg.EEBUSSerial
	if b.cfg.VolvoVIN != "" {
		identValue = b.cfg.VolvoVIN
	}
	idFeature.SetData(model.FunctionTypeIdentificationListData, &model.IdentificationListDataType{
		IdentificationData: []model.IdentificationDataType{
			{
				IdentificationId:    util.Ptr(model.IdentificationIdType(1)),
				IdentificationType:  util.Ptr(model.IdentificationTypeTypeUserrfidtag),
				IdentificationValue: util.Ptr(model.IdentificationValueType(identValue)),
				Authorized:          util.Ptr(true),
			},
		},
	})

	// 5. ElectricalConnection + Measurement server features (EVCC Scenario 6, EVCEM, EVSOC)
	ecFeature := evEntity.GetOrAddFeature(model.FeatureTypeTypeElectricalConnection, model.RoleTypeServer)
	if ecFeature == nil {
		return errors.New("could not add ElectricalConnection server feature to EV")
	}
	ecFeature.AddFunctionType(model.FunctionTypeElectricalConnectionDescriptionListData, true, false)
	ecFeature.AddFunctionType(model.FunctionTypeElectricalConnectionParameterDescriptionListData, true, false)
	ecFeature.AddFunctionType(model.FunctionTypeElectricalConnectionPermittedValueSetListData, true, false)

	measFeature := evEntity.GetOrAddFeature(model.FeatureTypeTypeMeasurement, model.RoleTypeServer)
	if measFeature == nil {
		return errors.New("could not add Measurement server feature to EV")
	}
	measFeature.AddFunctionType(model.FunctionTypeMeasurementDescriptionListData, true, false)
	measFeature.AddFunctionType(model.FunctionTypeMeasurementConstraintsListData, true, false)
	measFeature.AddFunctionType(model.FunctionTypeMeasurementListData, true, false)

	evEC, err := server.NewElectricalConnection(evEntity)
	if err != nil {
		return err
	}
	b.evEC = evEC
	evMeas, err := server.NewMeasurement(evEntity)
	if err != nil {
		return err
	}
	b.evMeasurement = evMeas

	phasesCount := uint(3)
	if b.cfg.ShellySinglePhase {
		phasesCount = 1
	}
	ecID, err := evEC.GetOrAddIdForDescription(model.ElectricalConnectionDescriptionDataType{
		PowerSupplyType:         util.Ptr(model.ElectricalConnectionVoltageTypeTypeAc),
		AcConnectedPhases:       util.Ptr(phasesCount),
		PositiveEnergyDirection: util.Ptr(model.EnergyDirectionTypeConsume),
	})
	if err != nil {
		return err
	}
	b.evECID = ecID

	// EVCC Scenario 6 power limits parameter + permitted value set
	powerLimitParamID := evEC.AddParameterDescription(model.ElectricalConnectionParameterDescriptionDataType{
		ElectricalConnectionId: ecID,
		VoltageType:            util.Ptr(model.ElectricalConnectionVoltageTypeTypeAc),
		ScopeType:              util.Ptr(model.ScopeTypeTypeACPowerTotal),
	})
	if powerLimitParamID == nil {
		return errors.New("could not add EV power limit parameter description")
	}
	b.evPowerLimitParamID = powerLimitParamID
	if err := evEC.UpdatePermittedValueSetForIds([]eebusapi.ElectricalConnectionPermittedValueSetForID{
		{
			ElectricalConnectionId: *ecID,
			ParameterId:            *powerLimitParamID,
			Data: model.ElectricalConnectionPermittedValueSetDataType{
				PermittedValueSet: []model.ScaledNumberSetType{
					{
						Value: []model.ScaledNumberType{*model.NewScaledNumberType(0)},
						Range: []model.ScaledNumberRangeType{
							{
								Min: model.NewScaledNumberType(b.cfg.EEBUSMinPowerW),
								Max: model.NewScaledNumberType(b.cfg.EEBUSMaxPowerW),
							},
						},
					},
				},
			},
		},
	}); err != nil {
		return err
	}

	// EVCEM per-phase power & current measurements
	for _, phase := range b.activePhases() {
		pID := evMeas.AddDescription(model.MeasurementDescriptionDataType{
			MeasurementType: util.Ptr(model.MeasurementTypeTypePower),
			CommodityType:   util.Ptr(model.CommodityTypeTypeElectricity),
			Unit:            util.Ptr(model.UnitOfMeasurementTypeW),
			ScopeType:       util.Ptr(model.ScopeTypeTypeACPower),
		})
		if pID == nil {
			return errors.New("could not add EV power measurement description")
		}
		evEC.AddParameterDescription(model.ElectricalConnectionParameterDescriptionDataType{
			ElectricalConnectionId:  ecID,
			MeasurementId:           pID,
			VoltageType:             util.Ptr(model.ElectricalConnectionVoltageTypeTypeAc),
			AcMeasuredPhases:        util.Ptr(phase),
			AcMeasuredInReferenceTo: util.Ptr(model.ElectricalConnectionPhaseNameTypeNeutral),
			AcMeasurementType:       util.Ptr(model.ElectricalConnectionAcMeasurementTypeTypeReal),
			AcMeasurementVariant:    util.Ptr(model.ElectricalConnectionMeasurandVariantTypeRms),
		})
		b.evPowerIDs[phase] = pID

		cID := evMeas.AddDescription(model.MeasurementDescriptionDataType{
			MeasurementType: util.Ptr(model.MeasurementTypeTypeCurrent),
			CommodityType:   util.Ptr(model.CommodityTypeTypeElectricity),
			Unit:            util.Ptr(model.UnitOfMeasurementTypeA),
			ScopeType:       util.Ptr(model.ScopeTypeTypeACCurrent),
		})
		if cID == nil {
			return errors.New("could not add EV current measurement description")
		}
		evEC.AddParameterDescription(model.ElectricalConnectionParameterDescriptionDataType{
			ElectricalConnectionId: ecID,
			MeasurementId:          cID,
			VoltageType:            util.Ptr(model.ElectricalConnectionVoltageTypeTypeAc),
			AcMeasuredPhases:       util.Ptr(phase),
			AcMeasurementType:      util.Ptr(model.ElectricalConnectionAcMeasurementTypeTypeReal),
			AcMeasurementVariant:   util.Ptr(model.ElectricalConnectionMeasurandVariantTypeRms),
		})
		b.evCurrentIDs[phase] = cID
	}

	// EVCEM EnergyCharged
	energyID := evMeas.AddDescription(model.MeasurementDescriptionDataType{
		MeasurementType: util.Ptr(model.MeasurementTypeTypeEnergy),
		CommodityType:   util.Ptr(model.CommodityTypeTypeElectricity),
		Unit:            util.Ptr(model.UnitOfMeasurementTypeWh),
		ScopeType:       util.Ptr(model.ScopeTypeTypeCharge),
	})
	if energyID == nil {
		return errors.New("could not add EV charged energy measurement description")
	}
	evEC.AddParameterDescription(model.ElectricalConnectionParameterDescriptionDataType{
		ElectricalConnectionId: ecID,
		MeasurementId:          energyID,
		VoltageType:            util.Ptr(model.ElectricalConnectionVoltageTypeTypeAc),
		AcMeasurementType:      util.Ptr(model.ElectricalConnectionAcMeasurementTypeTypeReal),
	})
	b.evEnergyID = energyID

	// EVSOC StateOfCharge
	socID := evMeas.AddDescription(model.MeasurementDescriptionDataType{
		MeasurementType: util.Ptr(model.MeasurementTypeTypePercentage),
		CommodityType:   util.Ptr(model.CommodityTypeTypeElectricity),
		Unit:            util.Ptr(model.UnitOfMeasurementTypepct),
		ScopeType:       util.Ptr(model.ScopeTypeTypeStateOfCharge),
	})
	if socID == nil {
		return errors.New("could not add EV SoC measurement description")
	}
	b.evSocID = socID

	measFeature.UpdateData(
		model.FunctionTypeMeasurementConstraintsListData,
		&model.MeasurementConstraintsListDataType{
			MeasurementConstraintsData: []model.MeasurementConstraintsDataType{
				{
					MeasurementId: socID,
					ValueRangeMin: model.NewScaledNumberType(0),
					ValueRangeMax: model.NewScaledNumberType(100),
					ValueStepSize: model.NewScaledNumberType(1),
				},
			},
		},
		nil,
		nil,
	)

	// Register EV Use Cases (EVCC, EVCEM, EVSOC, OPEV, OSCEV)
	evEntity.AddUseCaseSupport(
		model.UseCaseActorTypeEV,
		model.UseCaseNameTypeEVCommissioningAndConfiguration,
		"1.0.1",
		"release",
		true,
		[]model.UseCaseScenarioSupportType{1, 2, 3, 4, 5, 6, 7, 8},
	)
	evEntity.AddUseCaseSupport(
		model.UseCaseActorTypeEV,
		model.UseCaseNameTypeMeasurementOfElectricityDuringEVCharging,
		"1.0.1",
		"release",
		true,
		[]model.UseCaseScenarioSupportType{1, 2, 3},
	)
	evEntity.AddUseCaseSupport(
		model.UseCaseActorTypeEV,
		model.UseCaseNameTypeEVStateOfCharge,
		"1.0.0",
		"RC1",
		true,
		[]model.UseCaseScenarioSupportType{1},
	)

	// 6. LoadControl server feature on EV (lets Victron GX / ESS send charge limits)
	lcFeature := evEntity.GetOrAddFeature(model.FeatureTypeTypeLoadControl, model.RoleTypeServer)
	if lcFeature != nil {
		lcFeature.AddFunctionType(model.FunctionTypeLoadControlLimitDescriptionListData, true, false)
		lcFeature.AddFunctionType(model.FunctionTypeLoadControlLimitConstraintsListData, true, false)
		lcFeature.AddFunctionType(model.FunctionTypeLoadControlLimitListData, true, true)
		lcFeature.SetData(model.FunctionTypeLoadControlLimitDescriptionListData, &model.LoadControlLimitDescriptionListDataType{
			LoadControlLimitDescriptionData: []model.LoadControlLimitDescriptionDataType{
				{
					LimitId:        util.Ptr(model.LoadControlLimitIdType(1)),
					LimitType:      util.Ptr(model.LoadControlLimitTypeTypeSignDependentAbsValueLimit),
					LimitCategory:  util.Ptr(model.LoadControlCategoryTypeRecommendation),
					LimitDirection: util.Ptr(model.EnergyDirectionTypeConsume),
					Unit:           util.Ptr(model.UnitOfMeasurementTypeW),
					ScopeType:      util.Ptr(model.ScopeTypeTypeACPowerTotal),
				},
			},
		})
		lcFeature.SetData(model.FunctionTypeLoadControlLimitConstraintsListData, &model.LoadControlLimitConstraintsListDataType{
			LoadControlLimitConstraintsData: []model.LoadControlLimitConstraintsDataType{
				{
					LimitId:       util.Ptr(model.LoadControlLimitIdType(1)),
					ValueRangeMin: model.NewScaledNumberType(0),
					ValueRangeMax: model.NewScaledNumberType(b.cfg.EEBUSMaxPowerW),
					ValueStepSize: model.NewScaledNumberType(1),
				},
			},
		})
		lcFeature.SetData(model.FunctionTypeLoadControlLimitListData, &model.LoadControlLimitListDataType{
			LoadControlLimitData: []model.LoadControlLimitDataType{
				{
					LimitId:       util.Ptr(model.LoadControlLimitIdType(1)),
					IsLimitActive: util.Ptr(false),
					Value:         model.NewScaledNumberType(b.cfg.EEBUSMaxPowerW),
				},
			},
		})
		_ = lcFeature.AddWriteApprovalCallback(func(msg *spineapi.Message) {
			lcFeature.ApproveOrDenyWrite(msg, model.ErrorType{ErrorNumber: model.ErrorNumberTypeNoError})
			if msg == nil || msg.Cmd.LoadControlLimitListData == nil {
				return
			}
			b.mu.Lock()
			cb := b.onLimitCommand
			b.mu.Unlock()
			if cb == nil {
				return
			}
			for _, item := range msg.Cmd.LoadControlLimitListData.LoadControlLimitData {
				active := item.IsLimitActive != nil && *item.IsLimitActive
				var limitW *float64
				if item.Value != nil {
					v := item.Value.GetValue()
					limitW = &v
				}
				cb(limitW, nil, active)
			}
		})
		evEntity.AddUseCaseSupport(
			model.UseCaseActorTypeEV,
			model.UseCaseNameTypeOptimizationOfSelfConsumptionDuringEVCharging,
			"1.0.1",
			"release",
			true,
			[]model.UseCaseScenarioSupportType{1},
		)
	}

	b.evEntity = evEntity

	// Add entity to SPINE device
	b.svc.LocalDevice().AddEntity(evEntity)

	// Initialize EV measurements cleanly to 0
	return b.ApplyTelemetry(BridgeTelemetry{
		OperatingState: model.DeviceDiagnosisOperatingStateTypeStandby,
	})
}

func (b *EEBUSBridge) ApplyTelemetry(t BridgeTelemetry) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.evseDiagnosis != nil {
		b.evseDiagnosis.SetLocalOperatingState(t.OperatingState)
	}
	if b.evDiagnosis != nil {
		evOpState := t.OperatingState
		switch {
		case t.ChargerConnectionStatus == "FAULT" || t.ChargingStatus == "ERROR":
			evOpState = model.DeviceDiagnosisOperatingStateTypeFailure
		case t.ChargingStatus == "DONE" && !t.HomeChargingActive:
			evOpState = model.DeviceDiagnosisOperatingStateTypeFinished
		case t.HomeChargingActive:
			evOpState = model.DeviceDiagnosisOperatingStateTypeNormalOperation
		}
		b.evDiagnosis.SetLocalOperatingState(evOpState)
	}

	// Update EV connected/disconnected state on Identification & PermittedValueSet
	evConnected := t.CarConnected || t.HomeChargingActive
	if b.lastEVConnected == nil || *b.lastEVConnected != evConnected {
		connectedCopy := evConnected
		b.lastEVConnected = &connectedCopy

		if b.evEntity != nil {
			if idFeature := b.evEntity.FeatureOfTypeAndRole(model.FeatureTypeTypeIdentification, model.RoleTypeServer); idFeature != nil {
				identValue := b.cfg.EEBUSSerial
				if b.cfg.VolvoVIN != "" {
					identValue = b.cfg.VolvoVIN
				}
				idFeature.SetData(model.FunctionTypeIdentificationListData, &model.IdentificationListDataType{
					IdentificationData: []model.IdentificationDataType{
						{
							IdentificationId:    util.Ptr(model.IdentificationIdType(1)),
							IdentificationType:  util.Ptr(model.IdentificationTypeTypeUserrfidtag),
							IdentificationValue: util.Ptr(model.IdentificationValueType(identValue)),
							Authorized:          util.Ptr(evConnected),
						},
					},
				})
			}
		}

		if b.evEC != nil && b.evECID != nil && b.evPowerLimitParamID != nil {
			pvs := model.ElectricalConnectionPermittedValueSetDataType{
				PermittedValueSet: []model.ScaledNumberSetType{
					{
						Value: []model.ScaledNumberType{*model.NewScaledNumberType(0)},
					},
				},
			}
			if evConnected {
				pvs.PermittedValueSet[0].Range = []model.ScaledNumberRangeType{
					{
						Min: model.NewScaledNumberType(b.cfg.EEBUSMinPowerW),
						Max: model.NewScaledNumberType(b.cfg.EEBUSMaxPowerW),
					},
				}
			}
			_ = b.evEC.UpdatePermittedValueSetForIds([]eebusapi.ElectricalConnectionPermittedValueSetForID{
				{
					ElectricalConnectionId: *b.evECID,
					ParameterId:            *b.evPowerLimitParamID,
					Data:                   pvs,
				},
			})
		}
	}

	now := time.Now().UTC()

	if b.ucMPC != nil {
		mpcUpdates := []ucapi.UpdateMeasurementData{
			b.ucMPC.UpdateDataPowerTotal(t.PowerW, &now, nil),
			b.ucMPC.UpdateDataEnergyConsumed(t.TotalEnergyWh, &now, nil, nil, nil),
		}
		if b.cfg.ShellySinglePhase {
			mpcUpdates = append(mpcUpdates,
				b.ucMPC.UpdateDataPowerPhaseA(t.PhasePowersW["a"], &now, nil),
				b.ucMPC.UpdateDataCurrentPhaseA(t.PhaseCurrentsA["a"], &now, nil),
				b.ucMPC.UpdateDataVoltagePhaseA(t.PhaseVoltagesV["a"], &now, nil),
			)
		} else {
			mpcUpdates = append(mpcUpdates,
				b.ucMPC.UpdateDataPowerPhaseA(t.PhasePowersW["a"], &now, nil),
				b.ucMPC.UpdateDataPowerPhaseB(t.PhasePowersW["b"], &now, nil),
				b.ucMPC.UpdateDataPowerPhaseC(t.PhasePowersW["c"], &now, nil),
				b.ucMPC.UpdateDataCurrentPhaseA(t.PhaseCurrentsA["a"], &now, nil),
				b.ucMPC.UpdateDataCurrentPhaseB(t.PhaseCurrentsA["b"], &now, nil),
				b.ucMPC.UpdateDataCurrentPhaseC(t.PhaseCurrentsA["c"], &now, nil),
				b.ucMPC.UpdateDataVoltagePhaseA(t.PhaseVoltagesV["a"], &now, nil),
				b.ucMPC.UpdateDataVoltagePhaseB(t.PhaseVoltagesV["b"], &now, nil),
				b.ucMPC.UpdateDataVoltagePhaseC(t.PhaseVoltagesV["c"], &now, nil),
			)
		}
		if err := b.ucMPC.Update(mpcUpdates...); err != nil {
			return fmt.Errorf("update MPC measurements: %w", err)
		}
	}

	if b.evMeasurement != nil {
		ts := model.NewAbsoluteOrRelativeTimeTypeFromTime(now)
		evUpdates := make([]eebusapi.MeasurementDataForID, 0, 8)
		for _, phase := range b.activePhases() {
			phaseKey := strings.ToLower(string(phase))
			if pID := b.evPowerIDs[phase]; pID != nil {
				evUpdates = append(evUpdates, eebusapi.MeasurementDataForID{
					Id: *pID,
					Data: model.MeasurementDataType{
						ValueType:   util.Ptr(model.MeasurementValueTypeTypeValue),
						Timestamp:   ts,
						Value:       model.NewScaledNumberType(t.PhasePowersW[phaseKey]),
						ValueSource: util.Ptr(model.MeasurementValueSourceTypeMeasuredValue),
					},
				})
			}
			if cID := b.evCurrentIDs[phase]; cID != nil {
				evUpdates = append(evUpdates, eebusapi.MeasurementDataForID{
					Id: *cID,
					Data: model.MeasurementDataType{
						ValueType:   util.Ptr(model.MeasurementValueTypeTypeValue),
						Timestamp:   ts,
						Value:       model.NewScaledNumberType(t.PhaseCurrentsA[phaseKey]),
						ValueSource: util.Ptr(model.MeasurementValueSourceTypeMeasuredValue),
					},
				})
			}
		}
		if b.evEnergyID != nil {
			evUpdates = append(evUpdates, eebusapi.MeasurementDataForID{
				Id: *b.evEnergyID,
				Data: model.MeasurementDataType{
					ValueType:   util.Ptr(model.MeasurementValueTypeTypeValue),
					Timestamp:   ts,
					Value:       model.NewScaledNumberType(t.SessionEnergyWh),
					ValueSource: util.Ptr(model.MeasurementValueSourceTypeMeasuredValue),
				},
			})
		}
		if b.evSocID != nil && t.SocPercent != nil {
			evUpdates = append(evUpdates, eebusapi.MeasurementDataForID{
				Id: *b.evSocID,
				Data: model.MeasurementDataType{
					ValueType:   util.Ptr(model.MeasurementValueTypeTypeValue),
					Timestamp:   ts,
					Value:       model.NewScaledNumberType(*t.SocPercent),
					ValueSource: util.Ptr(model.MeasurementValueSourceTypeMeasuredValue),
				},
			})
		}
		if len(evUpdates) > 0 {
			if err := b.evMeasurement.UpdateDataForIds(evUpdates); err != nil {
				return fmt.Errorf("update EV measurements: %w", err)
			}
		}
	}

	return nil
}

// --- eebusapi.ServiceReaderInterface callbacks ---

func (b *EEBUSBridge) RemoteServiceConnected(svc eebusapi.ServiceInterface, identity shipapi.ServiceIdentity) {
	b.logger.Infof("eebus", "Remote service connected: %s", identity.String())

	b.mu.Lock()
	ski := strings.ToLower(identity.SKI)
	b.connectedSKIs[ski] = true
	b.trustedPeers[ski] = identity
	if err := saveTrustedPeers(b.peersFile, b.trustedPeers); err != nil {
		b.logger.Warnf("eebus", "Failed to save trusted peers: %v", err)
	}
	b.syncPeerStateLocked()
	b.mu.Unlock()
}

func (b *EEBUSBridge) RemoteServiceDisconnected(svc eebusapi.ServiceInterface, identity shipapi.ServiceIdentity) {
	b.logger.Warnf("eebus", "Remote service disconnected: %s", identity.String())

	b.mu.Lock()
	delete(b.connectedSKIs, strings.ToLower(identity.SKI))
	b.syncPeerStateLocked()
	b.mu.Unlock()
}

func (b *EEBUSBridge) VisibleRemoteMdnsServicesUpdated(svc eebusapi.ServiceInterface, entries []shipapi.RemoteMdnsService) {
	discovered := make([]DiscoveredService, 0, len(entries))
	for _, entry := range entries {
		discovered = append(discovered, DiscoveredService{
			Name:  entry.Name,
			SKI:   entry.Ski,
			Brand: entry.Brand,
			Model: entry.Model,
			Type:  entry.Type,
		})
	}
	b.state.SetDiscoveredServices(discovered)
	b.logger.Debugf("eebus", "mDNS discovery updated: %d remote EEBUS service(s) visible", len(discovered))
}

func (b *EEBUSBridge) ServiceUpdated(identity shipapi.ServiceIdentity) {
	b.logger.Debugf("eebus", "Remote service metadata updated: %s", identity.String())
	b.mu.Lock()
	ski := strings.ToLower(identity.SKI)
	if _, exists := b.trustedPeers[ski]; exists {
		b.trustedPeers[ski] = identity
		_ = saveTrustedPeers(b.peersFile, b.trustedPeers)
		b.syncPeerStateLocked()
	}
	b.mu.Unlock()
}

func (b *EEBUSBridge) ServicePairingDetailUpdate(identity shipapi.ServiceIdentity, detail *shipapi.ConnectionStateDetail) {
	stateName := connectionStateName(detail.State())
	if detail.Error() != nil {
		b.logger.Warnf("eebus", "Pairing state for %s: %s (%v)", identity.SKI, stateName, detail.Error())
	} else {
		b.logger.Infof("eebus", "Pairing state for %s: %s", identity.SKI, stateName)
	}

	if b.cfg.EEBUSAutoAccept && detail.State() == shipapi.ConnectionStateReceivedPairingRequest {
		b.logger.Infof("eebus", "Auto-accepting incoming SHIP pairing request from %s", identity.String())
		b.svc.RegisterRemoteService(identity)
	}

	b.mu.Lock()
	if detail.State() == shipapi.ConnectionStateTrusted || detail.State() == shipapi.ConnectionStateCompleted {
		b.trustedPeers[strings.ToLower(identity.SKI)] = identity
		_ = saveTrustedPeers(b.peersFile, b.trustedPeers)
	}
	b.syncPeerStateLocked()
	b.mu.Unlock()
}

func (b *EEBUSBridge) AllowWaitingForTrust(identity shipapi.ServiceIdentity) bool {
	b.logger.Infof("eebus", "AllowWaitingForTrust invoked for %s -> returning true", identity.String())
	return true
}

func (b *EEBUSBridge) ServiceAutoTrusted(svc eebusapi.ServiceInterface, identity shipapi.ServiceIdentity) {
	b.logger.Infof("eebus", "Service auto-trusted: %s", identity.String())
	b.mu.Lock()
	b.trustedPeers[strings.ToLower(identity.SKI)] = identity
	_ = saveTrustedPeers(b.peersFile, b.trustedPeers)
	b.syncPeerStateLocked()
	b.mu.Unlock()
}

func (b *EEBUSBridge) ServiceAutoTrustFailed(svc eebusapi.ServiceInterface, identity shipapi.ServiceIdentity, reason error) {
	b.logger.Warnf("eebus", "Service auto-trust failed for %s: %v", identity.String(), reason)
}

func (b *EEBUSBridge) ServiceAutoTrustRemoved(svc eebusapi.ServiceInterface, identity shipapi.ServiceIdentity, reason string) {
	b.logger.Warnf("eebus", "Service auto-trust removed for %s: %s", identity.String(), reason)
	b.mu.Lock()
	delete(b.trustedPeers, strings.ToLower(identity.SKI))
	_ = saveTrustedPeers(b.peersFile, b.trustedPeers)
	b.syncPeerStateLocked()
	b.mu.Unlock()
}

func (b *EEBUSBridge) syncPeerStateLocked() {
	peers := make([]PeerInfo, 0, len(b.trustedPeers))
	anyConnected := false
	for ski, id := range b.trustedPeers {
		connected := b.connectedSKIs[ski]
		if connected {
			anyConnected = true
		}
		stateLabel := "Trusted"
		if connected {
			stateLabel = "Connected"
		}
		peers = append(peers, PeerInfo{
			SKI:       id.SKI,
			ShipID:    id.ShipID,
			State:     stateLabel,
			Connected: connected,
			Trusted:   true,
		})
	}
	sort.Slice(peers, func(i, j int) bool {
		return peers[i].SKI < peers[j].SKI
	})

	pairingState := "waiting"
	pairingLabel := "Waiting for Pairing"
	if anyConnected {
		pairingState = "connected"
		pairingLabel = "Paired / Connected"
	} else if len(peers) > 0 {
		pairingState = "paired_disconnected"
		pairingLabel = "Paired (Disconnected)"
	}

	b.state.SetEEBUSPeers(pairingState, pairingLabel, peers)
}

func connectionStateName(state shipapi.ConnectionState) string {
	switch state {
	case shipapi.ConnectionStateNone:
		return "None"
	case shipapi.ConnectionStateQueued:
		return "Queued"
	case shipapi.ConnectionStateInitiated:
		return "Initiated"
	case shipapi.ConnectionStateReceivedPairingRequest:
		return "Pairing Request Received"
	case shipapi.ConnectionStateInProgress:
		return "Handshake In Progress"
	case shipapi.ConnectionStateTrusted:
		return "Trusted"
	case shipapi.ConnectionStatePin:
		return "PIN Required"
	case shipapi.ConnectionStateCompleted:
		return "Connected"
	case shipapi.ConnectionStateRemoteDeniedTrust:
		return "Remote Denied Trust"
	case shipapi.ConnectionStateError:
		return "Error"
	default:
		return fmt.Sprintf("State(%d)", state)
	}
}
