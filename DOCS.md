# PowerFlowCharger EEBUS Bridge

![PowerFlowCharger logo](logo.png)

A free, self-hosted **NotBurros PowerFlow** virtual EEBUS EVSE bridge (**model `DataEVChargerV1`**) that connects your **EEBUS EMS** (e.g. **Victron GX**) directly to **Car Web APIs** (e.g. **Volvo**) over native EEBUS — no dedicated EVCS hardware and no paid VRM Enode subscription required.

## Compatibility
- **EEBUS EMS:** Tested with **Victron GX (Venus OS v3.80+)**
- **Car APIs:** Tested with **Volvo** (Energy API v2) · **Coming soon:** **Tesla** (Fleet API — experimental UI preview included)

## Quick Setup
1. **Start the add-on** (if another service such as `evcc` already uses port `4712`, change `eebus_port` to `4713` under **Configuration**).
2. **Pair with your EEBUS EMS (e.g. Victron GX):** Open the Web UI (**Open Web UI** / sidebar), find your EEBUS EMS under **Discovered EEBUS Devices (mDNS)**, and click **Pair / Connect**. Approve **PowerFlowCharger** once in your EMS settings (on Victron GX: **Settings → Integrations → EEBUS Devices**).
3. **Connect your Car (Volvo):**
   - Under **Configuration**, set `enable_volvo: true`, `volvo_vin`, `volvo_api_key`, `volvo_client_id`, and `volvo_client_secret` (leave `volvo_refresh_token` blank).
   - Restart the add-on, open the Web UI, pick **Volvo** in **Car Account Setup**, click **Generate Login Link → Open Volvo Login**, and paste the redirected callback URL to save your rotating token automatically to `/data/volvo_token.json`.

## Home Charging & Controller Mode
- **`Charge` / `Off` buttons:** Because there is no GPS geofence yet, press **`Charge`** when plugged in at home and **`Off`** when finished. If an external controller pauses charging, the home session stays armed until you press **`Off`**.
- **Default controller mode:** **External Controlled** (ideal when using Frank Energie or another smart-charging controller). Victron GX always displays the charger regardless of mode.
- **Sessions:** All charging sessions are saved persistently to `/data/sessions.json` and shown in the Dashboard table.

## Persistent Storage (`/data`)
- `eebus-cert.pem` / `eebus-key.pem` — Fixed EEBUS identity (SKI); never delete if you want to keep pairing.
- `eebus-trusted-peers.json` — Trusted Victron GX peers.
- `volvo_token.json` — Rotated Volvo OAuth2 tokens.
- `sessions.json` — Charging session history (up to last 100 sessions).
- `control_state.json` — Persisted controller & home session toggles.
