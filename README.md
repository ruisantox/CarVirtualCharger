# PowerFlowCharger

![PowerFlowCharger logo](logo.png)

A modular Go + React service by **NotBurros** (**PowerFlow** brand, model **DataEVChargerV1**) that runs in Docker (and as a Home Assistant OS Add-on) to act as a **virtual EEBUS EVSE (Electric Vehicle Supply Equipment)** bridge for a **Victron GX device (Venus OS v3.80+)**.

**Tested with:** **Victron GX (Venus OS v3.80+)** and **Volvo** (Energy API v2). **Coming soon:** **Tesla** (Fleet API — experimental preview included).

It announces an EEBUS Charging Station (`EVSE` + `EV` entities) over mDNS (`_ship._tcp`), optionally enriches it with **Car API** telemetry (currently **Volvo Energy API v2**), provides a manual **Charge** button to mark home charging sessions, and serves a lightweight embedded React dashboard with live Server-Sent Events (SSE) logs and an in-app pairing guide.

> **For AI coding agents and contributors:** Read [AGENTS.md](AGENTS.md) before making changes to this repository.

---

## Screenshots

### Dashboard
![PowerFlowCharger Dashboard](docs/screenshots/dashboard.png)

### How It Works & Pairing Guide
![PowerFlowCharger Pairing Guide](docs/screenshots/pairing-guide.png)

---

## Architecture

```text
  Phase 2 (Optional, 20s charging poll)  Manual UI Control
  Car API (Volvo Energy API v2)      Home Charge Button
  (plugged, charging, SoC %, range)  (Start / Stop Home Session)
                 \                        /
                  v                      v
        +-------------------------------------------+
        |   Home Session & Telemetry State          |
        +-------------------------------------------+
                              |
                              v
        +-------------------------------------------+
        |   Phase 1 (Always Active): EEBUS Bridge   |
        |   mDNS _ship._tcp (UDP 5353)              |
        |   SHIP TLS WebSocket (:4712)              |
        |   EVSE [1]: EVSECC, MPC                   |
        |   EV [1,1]: EVCC, EVCEM, EVSOC            |
        +-------------------------------------------+
                    |                   |
                    v                   v
         Victron GX / VRM      Embedded Web UI & API
        (Venus OS v3.80+)      (http://0.0.0.0:8099)
```

---

## Phased Modules & Operating Modes

Each optional module can be toggled independently via environment variables (or `/data/options.json` under HAOS) and gracefully degrades to `disabled` or `unconfigured` if omitted.

| Mode (`telemetry.mode`) | Modules Active | Behavior Reported to Victron GX |
| --- | --- | --- |
| `phase1_test` | Phase 1 only (`ENABLE_VOLVO=false`) | Reports `Standby / 0 W` by default; pressing **Charge** starts a manual home charging session. |
| `volvo_only` | Phase 1 + Car API (Volvo) | Mirrors Car `chargerConnectionStatus`, `chargingStatus`, and SoC %. Pressing **Charge** marks an active home charging session. |

---

## Quick Start

### 1. Linux Docker / Docker Compose (Recommended for Victron GX)

`network_mode: host` is required so mDNS `_ship._tcp` multicast discovery (UDP `5353`) works between the container and your Victron GX device on the same LAN.

```bash
cp .env.example .env
# Edit .env as needed (defaults run Phase 1 test mode cleanly)
docker compose up -d --build
```

Then open `http://<HOST_IP>:8099` from any browser on your LAN.

To view logs or restart:

```bash
docker compose logs -f
docker compose restart
```

### 2. Home Assistant OS Add-on

The repository includes [repository.yaml](repository.yaml) and [config.yaml](config.yaml) with:

- `host_network: true` (mDNS discovery)
- `ingress: true` and `ingress_port: 8099` (built React UI uses `base: './'` and relative `./api/...` calls)
- Automatic `/data` persistence (including `/data/options.json`, which `LoadConfig()` reads automatically as fallback when environment variables are unset)

To install via HAOS Add-on Store:
1. Open **Settings → Add-ons → Add-on Store → ⋮ → Repositories**.
2. Add `https://github.com/ruisantox/CarVirtualCharger`.
3. Install **PowerFlowCharger EEBUS Bridge** and configure it in the **Configuration** tab.

### 3. Windows 11 `wslc` (WSL Containers) Note

`wslc` does not support `--network host` or `compose`, and `-p 8099:8099` binds only loopback unless `0.0.0.0` is specified. To preview the Web UI under `wslc`:

```bash
docker build -t car-virtual-charger:latest .
docker run --rm --name car-virtual-charger -p 0.0.0.0:8099:8099 -v ./data:/data car-virtual-charger:latest
```

Then open `http://127.0.0.1:8099` in Chrome (using `127.0.0.1` instead of `localhost` avoids Chrome trying IPv6 `::1` first).

> Automatic mDNS pairing with a physical Victron GX requires a host-networked Linux Docker host or Home Assistant OS add-on.

---

## Pairing with Victron GX (Venus OS v3.80+)

1. Ensure the container runs on the **same LAN** as the Victron GX with host networking (`UDP 5353` mDNS and `TCP 4712` SHIP reachable).
2. On the Victron GX screen or Remote Console, open **Settings → EEBUS**.
3. Look for the advertised device:
   - **Device Name:** `PowerFlowCharger` (default, customizable via `EEBUS_DEVICE_NAME`)
   - **Type:** `ChargingStation`
   - **Brand / Model:** `PowerFlow` / `DataEVChargerV1`
   - Match the **SKI** shown on the Web UI Pairing Card (or **How It Works & Pairing Guide** tab).
4. Click **Allow / Pair**. With `EEBUS_AUTO_ACCEPT=true` (default), pairing completes automatically and the Web UI badge switches to **Paired / Connected**.

> **Renaming without re-pairing:** Changing `EEBUS_DEVICE_NAME` (1–63 bytes) changes the mDNS service name and SPINE `DeviceName`, but does **not** change your persisted ECDSA P-256 certificate or SKI in `/data/eebus-cert.pem`.

---

## Configuration Reference

Configuration precedence is: **Environment Variable** > **`/data/options.json` (lowercase or uppercase key)** > **Default**.  
Note: `DATA_DIR` is read from the environment only (defaults to `/data`).

### Core & Phase 1 (EEBUS Virtual EVSE)

| Variable | Default | Notes / Validation |
| --- | --- | --- |
| `DATA_DIR` | `/data` | Directory for cert, key, trusted peers, Volvo token, and `options.json`. |
| `LOG_LEVEL` | `INFO` | `TRACE`, `DEBUG`, `INFO`, `WARN` (or `WARNING`), `ERROR`. |
| `WEB_PORT` | `8099` | `1..65535`; must differ from `EEBUS_PORT`. |
| `EEBUS_PORT` | `4712` | `1..65535`; must differ from `WEB_PORT`. |
| `EEBUS_DEVICE_NAME` | `PowerFlowCharger` | Friendly name shown in Victron GX (`1..63` bytes). |
| `EEBUS_VENDOR_CODE` | `NotBurros` | SPINE vendor code. |
| `EEBUS_BRAND` | `PowerFlow` | mDNS `brand=` TXT record and SPINE `BrandName`. |
| `EEBUS_MODEL` | `DataEVChargerV1` | mDNS `model=` TXT record and SPINE `DeviceCode`. |
| `EEBUS_SERIAL` | `PFC-000001` | Serial number used in SHIP ID, mDNS TXT, and SPINE metadata. |
| `EEBUS_COUNTRY` | `NL` | Certificate country code (2-letter ISO code). |
| `EEBUS_INTERFACES` | *(empty — all)* | Optional comma-separated interface list, e.g. `eth0,enp3s0`. |
| `EEBUS_AUTO_ACCEPT` | `true` | Auto-trust incoming SHIP pairing requests (`AllowWaitingForTrust` returns `true`). |
| `EEBUS_MDNS_PROVIDER` | `zeroconf` | `zeroconf` (recommended in Docker), `avahi`, or `all`. |
| `EEBUS_MIN_POWER_W` | `4140` (3-phase) / `1380` (1-phase) | Advertised EV minimum AC charging power in Watts. |
| `EEBUS_MAX_POWER_W` | `11000` (3-phase) / `3680` (1-phase) | Advertised EV maximum AC charging power in Watts. |

### Phase 2 (Optional Car API — Volvo Energy API v2)

| Variable | Default | Notes / Validation |
| --- | --- | --- |
| `ENABLE_VOLVO` | `false` | Enables the Car (Volvo) poller when `true` and credentials are complete. |
| `VOLVO_VIN` | *(empty)* | Vehicle VIN (automatically uppercased). |
| `VOLVO_API_KEY` | *(empty)* | Sent in the `vcc-api-key` HTTP header. |
| `VOLVO_CLIENT_ID` | *(empty)* | OAuth2 client ID (HTTP Basic Auth to token endpoint). |
| `VOLVO_CLIENT_SECRET` | *(empty)* | OAuth2 client secret. |
| `VOLVO_REFRESH_TOKEN` | *(empty)* | Initial refresh token seed; rotated tokens are persisted to `/data/volvo_token.json`. |
| `VOLVO_ACCESS_TOKEN` | *(empty)* | Optional direct bearer token if not using the refresh-token flow. |
| `VOLVO_TOKEN_URL` | `https://auth.volvocars.com/realms/volvocars/protocol/openid-connect/token` | OAuth2 token endpoint (Keycloak). |
| `VOLVO_API_BASE_URL` | `https://api.volvocars.com/energy/v2` | Energy API v2 base URL. |
| `VOLVO_POLL_INTERVAL_SECONDS` | `20` | Active poll interval in seconds (minimum `1`; HAOS schema: `10..3600`). Charging always polls every `20s`. |

---

## Embedded Web UI & HTTP API

The Go server listens on `http://0.0.0.0:8099` (IPv4 `tcp4`) and serves both the embedded React frontend and JSON/SSE API:

### Web UI Tabs
- **Dashboard** (`#dashboard`): Victron GX device-name callout (`Copy Name`), formatted SKI (`Copy SKI`), pairing status badge, discovered mDNS devices with **Pair / Connect**, the manual **Charge** button for starting/stopping home charging sessions, 4 telemetry cards (Power, Energy Counter, Car Connection, Car Battery SoC), and a live auto-scrolling log console with level/module/search filters.
- **How It Works & Pairing Guide** (`#guide`): Live Victron GX identity readout, 4-step pairing walkthrough, pipeline diagram, home charging session workflow, `/data` file table, and deployment notes.
- **Car (Volvo) OAuth2 & Adaptive Polling:** Interactive OAuth2 Setup Helper right inside the Dashboard UI (`Open Volvo Login` → paste callback URL → `Connect Car Account`), plus adaptive polling (`20s` while charging, configured active interval — default `20s` — when plugged/at-home, and `15m` idle backoff when disconnected/parked).

### API Endpoints
| Endpoint | Description |
| --- | --- |
| `GET /api/health` | Returns `{"status":"ok"}` (used by Docker `HEALTHCHECK`). |
| `GET /api/status` | Returns JSON snapshot with `service`, `modules`, `eebus` (including `device_name`, `mdns_service_name`, `brand`, `model`, `serial`, `device_type`, `ski`, `ship_id`, peers, discovered services), and `telemetry` (including `manual_home_charge`). |
| `POST /api/eebus/pair` | Initiates an outbound SHIP pairing/connection attempt for `{"ski":"...","name":"..."}`. |
| `POST /api/charge` | Starts or stops a manual home charging session (`{"active":true|false}`). |
| `POST /api/control/victron` | Enables or disables Victron ESS load control handling (`{"enabled":true|false}`). |
| `GET /api/sessions` | Returns persisted charging sessions from `/data/sessions.json` (newest first). |
| `GET /api/volvo/oauth/status` | Returns safe Car (Volvo) OAuth2 status metadata (no secrets). |
| `GET /api/volvo/oauth/url?redirect_uri=...` | Generates a Volvo Keycloak authorization URL with CSRF `state`. |
| `POST /api/volvo/oauth/exchange` | Exchanges a pasted callback URL or authorization `code` and saves `/data/volvo_token.json`. |
| `GET /api/logs?limit=200&level=ALL&module=ALL` | Returns up to the last 200 structured log entries from the in-memory ring buffer. |
| `GET /api/logs/stream?level=ALL&module=ALL` | Server-Sent Events (`event: log`) live stream with 20s `: ping` keep-alives. |

---

## Persistent Files (`/data`)

| File | Permissions | Purpose |
| --- | --- | --- |
| `eebus-cert.pem` | `0644` | Self-signed ECDSA P-256 certificate (keeps SKI constant across restarts). |
| `eebus-key.pem` | `0600` | Matching ECDSA P-256 private key. |
| `eebus-trusted-peers.json` | `0600` | Persisted paired/trusted Victron GX peers restored on startup. |
| `volvo_token.json` | `0600` | Latest rotated Volvo OAuth2 access and refresh tokens (written atomically). |
| `sessions.json` | `0600` | Persisted charging session history (up to last 100 sessions). |
| `control_state.json` | `0600` | Persisted `victron_control_enabled` and `manual_home_charge` toggles. |
| `options.json` | *(read-only)* | Home Assistant OS add-on options file (optional fallback). |

---

## Local Development & Verification

Prerequisites: **Node.js 22+**, **Go 1.25+** (or Go with `GOTOOLCHAIN=auto`), and **Docker**.

```bash
# 1. Build the React frontend FIRST (embedded into Go via //go:embed all:ui/dist)
npm --prefix ui run build

# 2. Tidy, vet, and run race-enabled Go tests
go mod tidy
go vet ./...
go test -race -v ./...

# 3. Build the multi-stage production container image
docker build -t car-virtual-charger:latest .
```

For frontend hot-reload during development, `ui/vite.config.js` proxies `/api` requests to `http://localhost:8099`.

---

## Troubleshooting

- **Victron GX does not discover `CarVirtualCharger`:**
  - Verify `network_mode: host` (Linux Docker) or `host_network: true` (HAOS) and that the GX device is on the same broadcast/multicast subnet (UDP `5353` not blocked by VLAN/firewall).
  - Try specifying `EEBUS_INTERFACES=eth0` (replace with your LAN NIC) if the host has multiple virtual/VPN interfaces.
  - Confirm `LOG_LEVEL=DEBUG` logs show mDNS announcements without errors.
- **SKI changed unexpectedly:**
  - Check that `./data` (or `/data`) is mounted persistently and contains both `eebus-cert.pem` and `eebus-key.pem`. Deleting or failing to mount `/data` causes a fresh certificate/SKI to be generated.
- **Car API (Volvo) returns `401` / refresh failure:**
  - Volvo rotates refresh tokens on every refresh and invalidates the old token immediately. Confirm `/data/volvo_token.json` is writable. To re-seed with a brand-new token, set the new `VOLVO_REFRESH_TOKEN` in `.env` and restart (the poller detects a changed seed via `source_refresh_tag`).
- **Web UI unreachable under Windows `wslc`:**
  - Run with `-p 0.0.0.0:8099:8099` (the Go server already binds IPv4 `tcp4` on `0.0.0.0:8099`) and open `http://127.0.0.1:8099` in Chrome (avoids IPv6 `::1` resolution).

---

## Derived vs. Measured Power

Without a local hardware power meter, PowerFlowCharger derives AC power values from cloud Car Web APIs using `DefaultPowerEstimator` in strict priority order:

1. **Car API `chargingPower`** (explicit `0 W` is respected; `kW` units are normalized to `W`).
2. **Car API `chargingCurrentLimit`** (`phases * 230 V * A`, clamped to `EEBUS_MAX_POWER_W`).
3. **Configured `EEBUS_MIN_POWER_W`** fallback while the vehicle reports active charging.
4. **`0 W`** (`none`) when no car data is available.

Because cloud Car APIs lag real-time hardware by seconds to minutes, PowerFlowCharger is designed to **follow** the vehicle's charging state for EEBUS EMS visibility and session tracking rather than drive a real-time closed-loop regulation controller. The Dashboard displays the provenance (`power_source`) next to the current power readout.

---

## LAN Security Model

- **Standalone Docker / Compose:** The embedded web UI and HTTP API are unauthenticated and assume a trusted home LAN. Anyone with network access to `WEB_PORT` can initiate EEBUS pairing, toggle home charging, or manage Car API tokens.
- **Home Assistant OS Add-on:** When `SUPERVISOR_TOKEN` is set, the HTTP middleware restricts access (except `/api/health`) to loopback and the Home Assistant Ingress proxy (`172.30.32.2`). Set `WEB_ALLOW_LAN=true` only if you intentionally want direct LAN access.
- **Cross-site protection:** Mutating `/api/` requests carrying a body require `Content-Type: application/json` (rejecting `text/plain` form posts with HTTP `415`).

---

## Software Bill of Materials (SBOM)

A CycloneDX SBOM covering Go module dependencies and licenses is published at [sbom.cdx.json](sbom.cdx.json). Regenerate it with Go tools:

```bash
go run github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod@v1.12.0 mod -json -licenses -output sbom.cdx.json
```

---

## Contributing & AI Agent Guide

See [AGENTS.md](AGENTS.md) for non-negotiable architectural invariants, exact library gotchas, copy-paste modification recipes, and the required verification checklist.
