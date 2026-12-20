import React from 'react';

export default function GuidePage({
  eebus,
  deviceName,
  mdnsName,
  brandName,
  modelName,
  serialNumber,
  deviceType,
  copiedName,
  copied,
  onCopyDeviceName,
  onCopySKI,
}) {
  return (
    <main id="guide-page" className="guide-stack" aria-label="How It Works and Pairing Guide">
      <section className="panel guide-card">
        <div className="section-label">EEBUS Device Identity</div>
        <div className="guide-card-header">
          <h2>What Your EEBUS EMS Will See</h2>
          <span className="status-badge badge-info">
            <span className="dot" />
            <span>Live from /api/status</span>
          </span>
        </div>
        <p className="guide-lead">
          When an EEBUS Energy Management System (for example, Victron GX) scans the local
          network over mDNS (<code>_ship._tcp</code>), match these exact identity fields before
          approving the pairing request.
        </p>

        <div className="guide-identity-grid">
          <div className="identity-tile">
            <span className="identity-tile-label">Device Name (mDNS)</span>
            <div className="identity-tile-value-row">
              <strong className="mono">{deviceName}</strong>
              <button
                type="button"
                className={`btn btn-sm ${copiedName ? 'btn-copied' : ''}`}
                onClick={onCopyDeviceName}
              >
                {copiedName ? 'Copied' : 'Copy'}
              </button>
            </div>
          </div>
          <div className="identity-tile">
            <span className="identity-tile-label">Brand &amp; Model</span>
            <strong className="mono">
              {brandName} / {modelName}
            </strong>
          </div>
          <div className="identity-tile">
            <span className="identity-tile-label">Device Type</span>
            <strong className="mono">{deviceType}</strong>
          </div>
          <div className="identity-tile">
            <span className="identity-tile-label">mDNS Service / Serial</span>
            <strong className="mono">
              {mdnsName} · {serialNumber}
            </strong>
          </div>
          <div className="identity-tile identity-tile-wide">
            <span className="identity-tile-label">SHIP ID</span>
            <strong className="mono">{eebus.ship_id || '—'}</strong>
          </div>
          <div className="identity-tile identity-tile-wide">
            <span className="identity-tile-label">Subject Key Identifier (SKI)</span>
            <div className="identity-tile-value-row">
              <code className="ski-box ski-box-fill">
                {eebus.ski_formatted || eebus.ski || 'Initializing certificate...'}
              </code>
              <button
                type="button"
                className={`btn btn-sm ${copied ? 'btn-copied' : ''}`}
                onClick={onCopySKI}
                disabled={!eebus.ski}
              >
                {copied ? 'Copied SKI' : 'Copy SKI'}
              </button>
            </div>
          </div>
        </div>

        <div className="guide-note">
          <strong>Customizing the name:</strong> Set <code>EEBUS_DEVICE_NAME</code> in your{' '}
          <code>.env</code>, <code>docker-compose.yml</code>, or Home Assistant add-on options
          (1–63 bytes). Renaming does <strong>not</strong> change your persisted SKI stored in{' '}
          <code>/data/eebus-cert.pem</code>.
        </div>
      </section>

      <section className="panel guide-card">
        <div className="section-label">Step-by-Step Setup</div>
        <h2>4-Step EEBUS EMS Pairing Walkthrough</h2>
        <ol className="guide-steps">
          <li className="guide-step">
            <span className="step-num">1</span>
            <div>
              <strong>Connect to the same LAN with host networking</strong>
              <p>
                Run the container with <code>network_mode: host</code> (or Home Assistant OS{' '}
                <code>host_network: true</code>) so mDNS discovery (<code>UDP 5353</code>) and
                the SHIP TLS WebSocket server (<code>TCP {eebus.port || 4712}</code>) are
                reachable directly from your EEBUS EMS (e.g. Victron GX).
              </p>
            </div>
          </li>
          <li className="guide-step">
            <span className="step-num">2</span>
            <div>
              <strong>Open EEBUS settings on your EMS</strong>
              <p>
                On your EMS interface, open its EEBUS pairing or discovery menu to inspect
                charging stations on the local subnet (for example, on Victron GX with Venus OS
                v3.80+, navigate to <code>Settings → EEBUS</code>).
              </p>
            </div>
          </li>
          <li className="guide-step">
            <span className="step-num">3</span>
            <div>
              <strong>Locate {deviceName} and verify the SKI</strong>
              <p>
                Look for <strong className="mono">{deviceName}</strong> ({brandName} {modelName}{' '}
                · {deviceType}). Confirm the first and last hex groups match the SKI shown on
                this page.
              </p>
            </div>
          </li>
          <li className="guide-step">
            <span className="step-num">4</span>
            <div>
              <strong>Approve / Trust the pairing request</strong>
              <p>
                {eebus.auto_accept
                  ? 'With EEBUS_AUTO_ACCEPT=true, PowerFlowCharger automatically approves incoming SHIP trust requests and updates the Dashboard badge to Paired / Connected.'
                  : 'With EEBUS_AUTO_ACCEPT=false (manual mode), approve the incoming request in your EMS and click Trust / Approve under Pending Trust Requests on the Dashboard.'}
              </p>
            </div>
          </li>
        </ol>
      </section>

      <section className="panel guide-card">
        <div className="section-label">Architecture Overview</div>
        <h2>How PowerFlowCharger Works</h2>
        <div className="flow-diagram" role="img" aria-label="Telemetry pipeline from Car API and manual Charge button through EEBUS bridge to EEBUS EMS">
          <div className="flow-stack">
            <div className="flow-node">
              <div className="flow-node-title">Car API (Volvo / Tesla)</div>
              <div className="flow-node-sub">Adaptive poll · Plugged, Status, SoC %</div>
            </div>
            <div className="flow-node">
              <div className="flow-node-title">Home Charge Button</div>
              <div className="flow-node-sub">Manual at-home session toggle</div>
            </div>
          </div>
          <div className="flow-arrow" aria-hidden="true">→</div>
          <div className="flow-node flow-node-accent">
            <div className="flow-node-title">Home Session State</div>
            <div className="flow-node-sub">Marks charging at home</div>
          </div>
          <div className="flow-arrow" aria-hidden="true">→</div>
          <div className="flow-node">
            <div className="flow-node-title">EEBUS SHIP/SPINE</div>
            <div className="flow-node-sub">TLS WebSocket :{eebus.port || 4712}</div>
          </div>
          <div className="flow-arrow" aria-hidden="true">→</div>
          <div className="flow-node">
            <div className="flow-node-title">EEBUS EMS</div>
            <div className="flow-node-sub">e.g. Victron GX / VRM</div>
          </div>
        </div>

        <div className="guide-grid">
          <article className="guide-subcard">
            <div className="guide-subcard-title">EEBUS EVSE Core (Always Active)</div>
            <p>
              Generates and persists an ECDSA P-256 certificate in <code>/data</code> so your
              SKI never changes across restarts. Announces an <code>EVSE</code> entity (
              <code>[1]</code>: <code>EVSECC</code>, <code>MPC</code>) and an <code>EV</code>{' '}
              entity (<code>[1,1]</code>: <code>EVCC</code>, <code>EVCEM</code>,{' '}
              <code>EVSOC</code>). When no car module is enabled, it stays visible and reports{' '}
              <strong>Standby / 0 W</strong> so pairing can be verified immediately.
            </p>
          </article>
          <article className="guide-subcard">
            <div className="guide-subcard-title">Car API — Volvo / Tesla (Optional)</div>
            <p>
              Supports <strong>Volvo Energy API v2</strong> and <strong>Tesla Fleet API</strong>.
              Uses adaptive polling (<code>20s</code> charging / configured active / <code>15m</code>{' '}
              idle) with exponential backoff on errors. Rotated OAuth2 refresh tokens are saved
              atomically to <code>/data/volvo_token.json</code> or <code>/data/tesla_token.json</code>.
            </p>
          </article>
          <article className="guide-subcard">
            <div className="guide-subcard-title">Derived vs. Measured Power</div>
            <p>
              Cloud Car APIs report power values derived by the vehicle (falling back from reported{' '}
              <code>chargingPower</code> to <code>chargingCurrentLimit</code> and configured EEBUS
              min power). Because cloud polls lag real time by seconds to minutes, PowerFlowCharger
              is follow-only for EEBUS EMS monitoring rather than real-time hardware regulation.
            </p>
          </article>
        </div>
      </section>

      <section className="guide-two-col">
        <article className="panel guide-card">
          <div className="section-label">Home Detection</div>
          <h2>Knowing When You Are Charging at Home</h2>
          <p>
            Cloud car APIs report charging status wherever your car is plugged in — including
            public chargers away from home. Use the <strong>Charge</strong> button on the
            Dashboard to explicitly mark a session as charging at home.
          </p>
          <div className="rule-example">
            <strong>Workflow:</strong> Plug in at home → start charging → press{' '}
            <strong>Charge</strong>. PowerFlowCharger reports an active home charging session
            to your EEBUS EMS (e.g. Victron GX). When finished, press <strong>Off</strong>.
          </div>
        </article>

        <article className="panel guide-card">
          <div className="section-label">Storage &amp; Networking</div>
          <h2>Persistence (<code>/data</code>) &amp; Deployment Notes</h2>
          <table className="data-table">
            <thead>
              <tr>
                <th>File</th>
                <th>Purpose</th>
              </tr>
            </thead>
            <tbody>
              <tr>
                <td className="mono">eebus-cert.pem</td>
                <td>Persistent ECDSA P-256 certificate (keeps SKI fixed)</td>
              </tr>
              <tr>
                <td className="mono">eebus-key.pem</td>
                <td>Private key (0600 permissions)</td>
              </tr>
              <tr>
                <td className="mono">eebus-trusted-peers.json</td>
                <td>Saved paired EEBUS EMS peers</td>
              </tr>
              <tr>
                <td className="mono">volvo_token.json / tesla_token.json</td>
                <td>Latest rotated Car OAuth2 tokens (0600 permissions)</td>
              </tr>
              <tr>
                <td className="mono">sessions.json</td>
                <td>Recorded home and away charging sessions</td>
              </tr>
              <tr>
                <td className="mono">options.json</td>
                <td>Home Assistant OS add-on options fallback</td>
              </tr>
            </tbody>
          </table>
          <p className="guide-footnote">
            <strong>Security tip:</strong> Leave <code>volvo_refresh_token</code> and{' '}
            <code>volvo_access_token</code> (or Tesla equivalents) blank in HA Configuration after
            signing in via OAuth2 so tokens are not duplicated in <code>options.json</code>, and
            enable <strong>encrypted backups</strong> in Home Assistant to protect <code>/data</code>{' '}
            at rest.
          </p>
          <p className="guide-footnote">
            <strong>Networking note:</strong> Linux Docker (<code>network_mode: host</code>) and
            Home Assistant OS (<code>host_network: true</code>) support mDNS multicast for
            automatic EEBUS EMS discovery. Standalone Docker trusts the local LAN; under HAOS,
            access is restricted to Ingress unless <code>WEB_ALLOW_LAN=true</code>.
          </p>
        </article>
      </section>
    </main>
  );
}
