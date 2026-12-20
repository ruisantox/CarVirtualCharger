# AGENTS.md — AI & Contributor Guide

Read this entire file before editing code in `CarVirtualCharger`. It documents strict invariants, exact library quirks, and copy-paste recipes so both humans and smaller/simpler AI models can make safe, accurate changes.

---

## 1. Non-Negotiable Rules (Read First)

1. **Always build the UI before Go:** `web.go` uses `//go:embed all:ui/dist`. Running `go test` or `go build` without running `npm --prefix ui run build` first will fail (or embed stale assets).
2. **Go toolchain version:** The EEBUS stack (`eebus-go v0.8.0`, `ship-go v0.7.0`, `spine-go v0.8.0`) requires **Go 1.25.0** (`Dockerfile` uses `golang:1.25-alpine`). Do not downgrade `go.mod` or the builder image.
3. **Never delete or overwrite `/data/eebus-cert.pem` or `/data/eebus-key.pem`:** Those files define the persistent EEBUS **SKI**. Regenerating them breaks existing Victron GX pairing.
4. **Never make re-entrant `service.Service` / Hub calls inside SHIP callbacks or while holding `EEBUSBridge.mu`:** For example, do **not** call `b.svc.PairingDetailFor(...)` inside `syncPeerStateLocked()` or pairing callbacks — it risks lock inversion / deadlocks. Derive peer state from `b.connectedSKIs` and `b.trustedPeers`.
5. **Keep `web.go` bound to IPv4 `tcp4` (`0.0.0.0:<WEB_PORT>`) with `WriteTimeout: 0`:**
   - `net.Listen("tcp4", ws.server.Addr)` is required because Windows `wslc`/Consommé port forwarding fails against IPv6-only `[::]:8099` sockets.
   - `WriteTimeout: 0` is required so SSE streams (`/api/logs/stream`) stay open indefinitely.
6. **Keep frontend API URLs relative and Vite `base: './'`:** Always use `./api/...` (never `/api/...`) in `ui/src/App.jsx` and keep `base: './'` in `ui/vite.config.js` so Home Assistant OS Ingress reverse-proxy paths work.
7. **Keep `ui/` self-contained with zero external CDNs:** Use plain React + vanilla CSS in `ui/src/index.css`. Do not add Tailwind CDN or external font/script URLs; the UI must work on offline LANs.
8. **Never add `map: - data:rw` to `config.yaml`:** HAOS Supervisor mounts `/data` automatically and rejects `data` inside `map:`.
9. **Never commit or print secrets or runtime files:** Keep `data/`, `.env`, `ui/node_modules/`, `ui/dist/`, and compiled binaries untracked (`.gitignore` handles these). Keep `ui/package-lock.json` tracked (`Dockerfile` runs `npm ci`).
10. **Run the full verification checklist (Section 6) before finishing** any code change.
11. **Core product vision — strictly EEBUS ↔ Car Web APIs:** PowerFlowCharger connects a **Victron GX (EEBUS)** directly to **Car Web APIs** (currently **Volvo Energy API v2**). Do **not** assume or require smart wallbox hardware control. In UI and user-facing docs, refer to the vehicle integration as **Car** (with **Volvo** as the current specialization) and keep Shelly references hidden until explicitly requested.

---

## 2. Repository Map

| File | Responsibility | Key Symbols |
| --- | --- | --- |
| `main.go` | Process entrypoint, telemetry fusion state machine, graceful shutdown | `AppState`, `EEBUSStatus`, `BridgeTelemetry`, `StatusSnapshot`, `NewAppState`, `SetEEBUSIdentity`, `recomputeLocked`, `main` |
| `config.go` | Env var + `/data/options.json` config loading and validation | `Config`, `LoadConfig`, `Validate`, `VolvoTokenFile`, `VolvoConfigured`, `ShellyConfigured` |
| `eebus.go` | Phase 1 EEBUS virtual EVSE, persistent ECDSA P-256 cert, mDNS `_ship._tcp`, SPINE entities/use cases, SHIP callbacks | `EEBUSBridge`, `PeerInfo`, `DiscoveredService`, `FormatSKI`, `writeFileAtomic`, `loadOrCreateEEBUSCertificate`, `NewEEBUSBridge`, `ApplyTelemetry`, `AllowWaitingForTrust` |
| `car_provider.go` | SOLID `CarProvider` / `CarTelemeter` / `CarAccountManager` / `CarController` / `PowerMeter` / `TelemetrySink` interfaces, shared lock-free `oauthTokenStore`, and adaptive polling with exponential error backoff | `CarState`, `CarOAuthStatus`, `CarProvider`, `CarController`, `PowerMeter`, `TelemetrySink`, `oauthTokenStore`, `computeBackoffInterval`, `runAdaptiveCarPoller` |
| `fusion.go` | Pure deterministic telemetry fusion, poll-interval-aware staleness check, and derived `PowerEstimator` | `PowerEstimator`, `DefaultPowerEstimator`, `isCarDataUsable`, `FusionInput`, `FusionOutput`, `FuseTelemetry` |
| `volvo.go` | Phase 2 Volvo Energy API v2 implementation of `CarProvider` with kW unit and paused-status normalization | `VolvoPoller`, `NewVolvoPoller`, `PollOnce`, `CheckCapabilities`, `RunAdaptive` |
| `tesla.go` | Tesla Fleet API implementation of `CarProvider` | `TeslaPoller`, `NewTeslaPoller`, `PollOnce`, `RunAdaptive` |
| `sessions.go` | Persistent charging session store (`/data/sessions.json`), corrupt backup, restart recovery, timezone-aware filtering, and control state (`/data/control_state.json`) | `ChargingSession`, `SessionStore`, `ControlState`, `FilterSessionsInLocation`, `loadControlState`, `saveControlState` |
| `shelly.go` | Legacy/optional Phase 3 Shelly Pro 3EM local RPC poller (code retained, hidden from UI & docs) | `ShellyState`, `ShellyPoller`, `NewShellyPoller`, `PollOnce`, `Run` |
| `web.go` | Embedded UI static server + JSON/SSE HTTP API on `tcp4 0.0.0.0:<WEB_PORT>` | `embeddedUIFS`, `WebServer`, `NewWebServer`, `Start`, `handleHealth`, `handleStatus`, `handlePair`, `handleCharge`, `handleVictronControl`, `handleSessions`, `handleVolvoOAuth*`, `handleTeslaOAuth*` |
| `logger.go` | 200-entry ring buffer logger, SSE pub/sub, `ship-go` logging adapter | `MaxLogBufferSize`, `LogLevel`, `LogEntry`, `RingLogger`, `EEBUSLogger` |
| `bridge_test.go` | Unit/integration tests (cert persistence, EEBUS setup/SPINE, Volvo rotation + 401 retry, Shelly 3p/1p, fusion filter, HTTP/SSE, `options.json`, Tesla OAuth, sessions/CSV) | `testBaseConfig`, 10 `Test*` functions |
| `nonhappy_test.go` | Non-happy flow, recovery, concurrency, pure fusion, `PowerEstimator`, backoff, token-file validation, and timezone filter unit tests | `TestWebNonHappyPaths`, `TestSessionStoreRecovery`, `TestFuseTelemetryStalenessAndTeslaOnly`, `TestPowerEstimatorPriorityChain`, `TestVolvoUnitPauseAndErrorPaths`, `TestOAuthStatePreservationAndDirectToken`, `TestOAuthStatusDoesNotBlockDuringRefresh`, `TestTeslaRefreshFailurePath`, `TestComputeBackoffInterval`, `TestConfigTokenFileValidation`, `TestSessionsEndpointQueryValidationAndTimezone` |
| `sbom.cdx.json` | CycloneDX Software Bill of Materials generated with `cyclonedx-gomod` | — |
| `ui/src/App.jsx` | React single-page app shell coordinating state, polling `./api/status` (2s), SSE `./api/logs/stream`, and tabs | `App` |
| `ui/src/components/` | Modular UI components (`Header`, `TelemetryCards`, `ChargeControlBar`, `CarAccountSetup`, `EebusPairingPanel`, `SessionsView`, `GuidePage`, `LogConsole`) | — |
| `ui/src/utils/formatters.js` | Shared UI formatting, clipboard fallback, and session helpers | — |
| `ui/src/index.css` | Vanilla CSS dark hardware-telemetry theme (responsive down to `<= 680px`) | `.app-shell`, `.nav-tabs`, `.device-identity-callout`, `.guide-stack`, `.flow-diagram` |
| `ui/vite.config.js` | Vite config with `base: './'` and dev `/api` proxy to `:8099` | — |
| `Dockerfile` | 3-stage build: `node:22-alpine` → `golang:1.25-alpine` → `alpine:3.21` | `HEALTHCHECK` on `/api/health` |
| `docker-compose.yml` | Host-networked Compose service mounting `./data:/data` | `network_mode: host` |
| `config.yaml` | Home Assistant OS Add-on manifest (`host_network: true`, `ingress: true`) | `options`, `schema` |
| `.env.example` | Annotated environment variable template | — |
| `README.md` | Human-facing documentation | — |
| `AGENTS.md` | This file | — |

---

## 3. Architecture, State Machine & Concurrency Rules

### Telemetry Fusion (`AppState.recomputeLocked()` in `main.go`)
Only four modes exist:
1. `phase1_test` (`!volvoEnabled && !shellyEnabled`): `Standby (Phase 1 Test Mode)`, `0 W`.
2. `shelly_only` (`!volvoEnabled && shellyEnabled`): Active charging when `shellyState.Available && shellyState.PowerW > cfg.ShellyActiveThreshold`.
3. `volvo_only` (`volvoEnabled && !shellyEnabled`): Mirrors Volvo `CONNECTED` / `CHARGING` without Watt/Wh meter data.
4. `volvo_and_shelly` (`volvoEnabled && shellyEnabled`):
   - Active home charging **only** when `shellyActivePower` (`PowerW > ShellyActiveThreshold`, default `50.0 W`).
   - Otherwise, if `volvoCharging || volvoState.ChargingType == "DC"`, sets `PublicChargerIgnored = true`, `HomeChargingActive = false`, `CarConnected = false`, `CarCharging = false`, `OperatingState = Standby`, and `PowerW = 0`.
   - Session energy (`SessionEnergyWh`) resets when `HomeChargingActive` transitions `false -> true`.

### Mutex Boundaries (Do Not Violate)
- `applyMu` (`main.go`): Serializes `bridge.ApplyTelemetry(t)` calls from the Volvo and Shelly goroutines.
- `AppState.mu`: Protects all `AppState` fields. Never call `bridge.*` while holding `AppState.mu`.
- `EEBUSBridge.mu`: Protects `trustedPeers`, `connectedSKIs`, and SPINE measurement updates. Keep `b.state.SetEEBUSPeers(...)` safe (it acquires `AppState.mu` only — never calls back into `EEBUSBridge`).
- `VolvoPoller.mu`: Protects `tokens` read/refresh/save.
- `RingLogger.mu`: Unlocked **before** writing to `out` or sending to subscriber channels (non-blocking `select { case ch <- entry: default: }`).

---

## 4. Known Library & API Gotchas (Exact Facts — Do Not Guess)

### `eebus-go` / `ship-go` / `spine-go`
- **Local SPINE entities:**
  - `EVSE` entity at address `[1]`: `DeviceClassification` + `DeviceDiagnosis` (`EVSECC` Scenarios 1 & 2) and `MPC` (`mu/mpc`).
  - `EV` entity at address `[1, 1]`: `DeviceClassification`, `DeviceDiagnosis`, `DeviceConfiguration`, `Identification`, `ElectricalConnection`, `Measurement` (`EVCC`, `EVCEM`, `EVSOC`).
- **Exact type names that trip up models:**
  - `ucapi.UpdateMeasurementData` comes from `ucapi "github.com/enbility/eebus-go/usecases/api"`, **not** package `mpc`.
  - Percentage unit enum is `model.UnitOfMeasurementTypepct` (lowercase `pct`).
  - Three-phase enum is `model.ElectricalConnectionPhaseNameTypeAbc`.
- **Device naming & mDNS:**
  - `eebusCfg.SetAlternateMdnsServiceName(deviceName)` sets the `_ship._tcp` mDNS instance name shown by Victron GX.
  - `EEBUS_DEVICE_NAME` must be `1..63` bytes (RFC 6763 DNS-SD limit, validated in `Config.Validate()`).
  - `shipIdent` replaces spaces with `-` when passed to `eebusCfg.SetAlternateIdentifier(shipIdent)`.
  - `DeviceName`, `ManufacturerLabel`, and `ManufacturerDescription` on EVSE `DeviceClassification` use `b.mdnsServiceName`.
  - `LoadConfig()` defaults `EEBUS_MODEL` to the value of `EEBUS_DEVICE_NAME` unless explicitly overridden.
  - `mDNS` TXT records emitted by `ship-go/mdns` include `txtvers=1`, `path`, `id`, `ski`, `brand`, `model`, `type`, `register`, `serial`, and `cat`.

### Volvo Energy API v2 (`volvo.go`)
- Uses the **Keycloak** OAuth2 token URL: `https://auth.volvocars.com/realms/volvocars/protocol/openid-connect/token`.
- Refresh request sends `grant_type=refresh_token` + `refresh_token` as `application/x-www-form-urlencoded` with **HTTP Basic Auth** (`VOLVO_CLIENT_ID`, `VOLVO_CLIENT_SECRET`).
- State request calls `GET {VOLVO_API_BASE_URL}/vehicles/{VIN}/state` with `Authorization: Bearer <token>` and `vcc-api-key: <VOLVO_API_KEY>`.
- Refresh tokens rotate on every refresh. Persist atomically with `writeFileAtomic(path, data, 0o600)`.
- `SourceRefreshTag` in `volvo_token.json` lets a newly configured `VOLVO_REFRESH_TOKEN` env var override an older persisted file cleanly.
- On HTTP `401`, `PollOnce()` forces one refresh and retries once.

### Shelly Pro 3EM (`shelly.go`)
- Endpoint: `GET <target>/rpc/Shelly.GetStatus` (`http://` is auto-prefixed if omitted).
- 3-phase mode (`SHELLY_SINGLE_PHASE=false`): reads `em:0` (`total_act_power`, `{a,b,c}_act_power`, `{a,b,c}_current`, `{a,b,c}_voltage`) and `emdata:0` (`total_act`).
- Single-phase mode (`SHELLY_SINGLE_PHASE=true`): reads `em1:<ch>` and `em1data:<ch>` (`ch` = `SHELLY_PHASE_CHANNEL`, `0..2`), mapping values onto phase key `"a"`.
- If `SHELLY_PASSWORD` is set without `SHELLY_USERNAME`, Basic Auth username defaults to `"admin"`.

### Configuration (`config.go` & `bridge_test.go`)
- Precedence: `os.LookupEnv(KEY)` (non-empty trimmed) > `options.json` (`strings.ToLower(KEY)` or `KEY`) > default.
- Exception: `DATA_DIR` is read only via `os.Getenv("DATA_DIR")`.
- **Important:** `testBaseConfig(t)` in `bridge_test.go` constructs `Config{...}` directly without calling `LoadConfig()`. Whenever you add a required/validated field to `Config`, you must also populate it in `testBaseConfig(t)`.

---

## 5. Copy-Paste Recipes for Common Tasks

### Recipe A: Add a New Config Option
1. Add default constant and field on `Config` in `config.go`.
2. Read it in `LoadConfig()` via `src.getString` / `getBool` / `getInt` / `getFloat`, and validate it in `Config.Validate()`.
3. Add it to `testBaseConfig(t)` in `bridge_test.go` (if validated or non-zero default matters).
4. Add it to `.env.example` and `docker-compose.yml` (`environment:`).
5. Add lowercase key to both `options:` and `schema:` in `config.yaml` (never add `data` to `map:`).
6. Document it in the Configuration Reference table in `README.md`.

### Recipe B: Expose a New Field in `/api/status` and React UI
1. Add field with `json:"snake_case"` tag to `EEBUSStatus` or `BridgeTelemetry` in `main.go`.
2. Populate it in `NewAppState`, setter, or `recomputeLocked()` (and copy pointer/map fields in `cloneTelemetry` / `Snapshot` to avoid data races).
3. Assert the new field in `TestWebServerEndpointsAndSSE` in `bridge_test.go`.
4. Render it in `ui/src/App.jsx` with safe fallback (e.g., `status?.eebus?.new_field || '—'`).
5. Follow Recipe D and Section 6.

### Recipe C: Modify EEBUS SPINE Telemetry
1. Update `setupEVSEEntity()`, `setupEVEntity()`, or `ApplyTelemetry()` in `eebus.go`.
2. Keep `b.mu.Lock()` / `defer b.mu.Unlock()` in `ApplyTelemetry()` and do not call `AppState` or Hub pairing methods inside the lock.
3. Verify the change in `TestEEBUSBridgeSetupAndTelemetry` in `bridge_test.go`.

### Recipe D: Edit the React UI
1. Edit `ui/src/App.jsx` and/or `ui/src/index.css`.
2. Keep API calls relative (`./api/...`), no external CDNs, and check `.guide-step > div > strong` scoping when styling nested elements inside guide cards.
3. Keep clipboard copy fallback (`copyTextFallback`) working on plain HTTP (`!window.isSecureContext`).
4. Run `npm --prefix ui run build` before running any Go command.

---

## 6. Mandatory Verification Checklist

Run these commands in order from the repository root after editing code (for docs-only changes, at least verify `git status` and run `go test -race ./...`):

```bash
# 1. Build embedded React frontend FIRST
npm --prefix ui run build

# 2. Tidy, vet, and run race-enabled tests
go mod tidy
go vet ./...
go test -race -v ./...

# 3. Verify production multi-stage Docker build
docker build -t car-virtual-charger:latest .
```

Expected results:
- `vite build` completes with exit code `0` and updates `ui/dist/`.
- `go vet ./...` prints nothing and exits `0`.
- `go test -race -v ./...` passes all tests (`PASS`) with zero data races.
- `docker build` succeeds cleanly.
- If replacing a running container, keep `-v <path>/data:/data` intact so the SKI does not change.

---

## 7. When to Stop and Ask the User

Stop and ask for clarification instead of guessing if:
- A task needs real hardware/credentials you do not have (live Victron GX pairing, real Volvo OAuth2 tokens/VIN, or LAN Shelly Pro 3EM access).
- A requested change would alter or break `/data` file formats, remove/rename existing `/api/status` JSON keys, or rotate/regenerate the EEBUS certificate/SKI.
- Verification fails twice on the same error — report the exact command, error output, and what you tried instead of trying workarounds blindly.
- You need to push or deploy somewhere other than `origin/main` or modify secrets.
