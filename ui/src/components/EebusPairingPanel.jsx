import React from 'react';
import { pairingBadgeClass } from '../utils/formatters.js';

export default function EebusPairingPanel({
  eebus,
  telemetry,
  deviceName,
  brandName,
  modelName,
  deviceType,
  pendingPeerCount,
  isEebusExpanded,
  copiedName,
  copied,
  pairingBusySki,
  pairFeedback,
  activePhases,
  phasesBusy,
  phasesFeedback,
  onToggleExpanded,
  onCopyDeviceName,
  onCopySKI,
  onOpenGuide,
  onPairService,
  onTogglePhase,
}) {
  return (
    <section className="panel pairing-card" aria-label="EEBUS Pairing">
      <div className="collapsible-header">
        <div className="collapsible-title-group">
          <span className="log-toolbar-title">EEBUS SHIP / SPINE Endpoint</span>
          <span
            id="victron-pairing-badge"
            className={`status-badge ${pairingBadgeClass(eebus.pairing_state)}`}
          >
            <span className="dot" />
            <span>{eebus.pairing_label || 'Waiting for Pairing'}</span>
          </span>
          {pendingPeerCount > 0 && (
            <span className="status-badge badge-warn">
              <span className="dot" />
              <span>{pendingPeerCount} pending</span>
            </span>
          )}
        </div>
        <button
          type="button"
          className="btn btn-sm"
          onClick={onToggleExpanded}
        >
          {isEebusExpanded ? 'Hide' : 'Details'}
        </button>
      </div>

      {isEebusExpanded && (
        <>
          <div className="pairing-top">
            <div className="pairing-main">
              <div className="device-identity-callout" aria-label="Device name advertised to EEBUS EMS">
                <div className="callout-label">Look for this device in your EEBUS EMS (e.g. Victron GX → Settings → EEBUS)</div>
                <div className="callout-row">
                  <div className="callout-name-group">
                    <span className="callout-device-name" id="eebus-device-name">
                      {deviceName}
                    </span>
                    <span className="status-badge badge-info">
                      <span className="dot" />
                      <span>{deviceType}</span>
                    </span>
                  </div>
                  <button
                    type="button"
                    id="copy-name-button"
                    className={`btn btn-sm ${copiedName ? 'btn-copied' : ''}`}
                    onClick={onCopyDeviceName}
                  >
                    {copiedName ? 'Copied Name' : 'Copy Name'}
                  </button>
                </div>
                <div className="callout-meta">
                  Brand: <strong className="mono">{brandName}</strong> · Model:{' '}
                  <strong className="mono">{modelName}</strong> · mDNS:{' '}
                  <strong className="mono">_ship._tcp</strong>
                </div>
              </div>

              <div className="ski-row">
                <code className="ski-box" id="eebus-ski-value">
                  {eebus.ski_formatted || eebus.ski || 'Initializing certificate...'}
                </code>
                <button
                  type="button"
                  id="copy-ski-button"
                  className={`btn ${copied ? 'btn-copied' : ''}`}
                  onClick={onCopySKI}
                  disabled={!eebus.ski}
                >
                  {copied ? 'Copied SKI' : 'Copy SKI'}
                </button>
              </div>
            </div>

            <div className="pairing-side">
              <div className="meta-item">
                <span>SHIP ID:</span>
                <strong className="mono">{eebus.ship_id || '—'}</strong>
              </div>
              <button
                type="button"
                id="open-guide-button"
                className="btn btn-sm"
                onClick={onOpenGuide}
              >
                Pairing Guide →
              </button>
            </div>
          </div>

          <div className="pairing-meta-grid">
            <div className="meta-item">
              <span>SHIP Port:</span>
              <strong className="mono">{eebus.port || 4712}</strong>
            </div>
            <div className="meta-item">
              <span>Auto-Accept:</span>
              <strong>{eebus.auto_accept ? 'Enabled' : 'Manual'}</strong>
            </div>
            <div className="meta-item">
              <span>Use Cases:</span>
              <strong className="mono">{(eebus.use_cases || []).join(' · ') || '—'}</strong>
            </div>
            <div className="meta-item">
              <span>Operating Mode:</span>
              <strong>{telemetry.operating_label || 'Standby'}</strong>
            </div>
          </div>

          <div className="phase-selector-box" aria-label="Active EEBUS Phases">
            <div className="phase-selector-header">
              <span className="section-label">Active Phases (Car → EEBUS)</span>
              <span className="phase-selector-hint">
                {(() => {
                  const selected = Array.isArray(activePhases) && activePhases.length > 0
                    ? activePhases
                    : ['a', 'b', 'c'];
                  const labels = selected
                    .map((p) => (p === 'a' ? 'L1' : p === 'b' ? 'L2' : p === 'c' ? 'L3' : p))
                    .join(', ');
                  return selected.length === 1
                    ? `All car power on ${labels}`
                    : `Split evenly across ${labels}`;
                })()}
              </span>
            </div>
            <div className="phase-checkbox-row">
              {[
                { key: 'a', label: 'L1' },
                { key: 'b', label: 'L2' },
                { key: 'c', label: 'L3' },
              ].map((phase) => {
                const selected = Array.isArray(activePhases) && activePhases.length > 0
                  ? activePhases
                  : ['a', 'b', 'c'];
                const checked = selected.includes(phase.key);
                return (
                  <label
                    key={phase.key}
                    className={`phase-checkbox ${checked ? 'phase-checkbox-active' : ''}`}
                    htmlFor={`eebus-phase-${phase.label.toLowerCase()}`}
                  >
                    <input
                      id={`eebus-phase-${phase.label.toLowerCase()}`}
                      type="checkbox"
                      checked={checked}
                      disabled={phasesBusy}
                      onChange={() => onTogglePhase(phase.key)}
                    />
                    <span>{phase.label}</span>
                  </label>
                );
              })}
            </div>
            {phasesFeedback && (
              <div className={`pair-feedback ${phasesFeedback.ok ? 'pair-feedback-ok' : 'pair-feedback-err'}`}>
                {phasesFeedback.text}
              </div>
            )}
          </div>

          {Array.isArray(eebus.connected_peers) && eebus.connected_peers.length > 0 && (
            <div className="peer-list" aria-label="Paired Peers">
              {eebus.connected_peers.map((peer) => (
                <div className="peer-pill" key={peer.ski}>
                  <span>{peer.connected ? 'Connected:' : 'Trusted:'}</span>
                  <span className="mono">{peer.ship_id || peer.ski.slice(0, 12)}</span>
                </div>
              ))}
            </div>
          )}

          {Array.isArray(eebus.pending_peers) && eebus.pending_peers.length > 0 && (
            <div className="discovered-section" aria-label="Pending Trust Requests">
              <div className="section-label">Pending Trust Requests (Manual Approval)</div>
              <div className="discovered-list">
                {eebus.pending_peers.map((peer) => {
                  const skiKey = String(peer.ski || '').toLowerCase();
                  const isBusy = pairingBusySki === skiKey;
                  return (
                    <div className="discovered-row pending-row" key={peer.ski}>
                      <div className="discovered-info">
                        <div className="discovered-name">
                          <strong>{peer.ship_id || 'Incoming EEBUS Device'}</strong>
                          <span className="discovered-meta">Waiting for approval</span>
                        </div>
                        <code className="discovered-ski">{peer.ski}</code>
                      </div>
                      <button
                        type="button"
                        className="btn btn-sm btn-charge-active"
                        onClick={() => onPairService({ ski: peer.ski, name: peer.ship_id || '' })}
                        disabled={!peer.ski || isBusy}
                      >
                        {isBusy ? 'Approving…' : 'Trust / Approve'}
                      </button>
                    </div>
                  );
                })}
              </div>
            </div>
          )}

          {Array.isArray(eebus.discovered_services) && eebus.discovered_services.length > 0 && (
            <div className="discovered-section" aria-label="Discovered EEBUS Devices">
              <div className="section-label">Discovered EEBUS Devices (mDNS)</div>
              <div className="discovered-list">
                {eebus.discovered_services.map((svc) => {
                  const skiKey = String(svc.ski || '').toLowerCase();
                  const isConnected = (eebus.connected_peers || []).some(
                    (peer) => String(peer.ski || '').toLowerCase() === skiKey && peer.connected
                  );
                  const isBusy = pairingBusySki === skiKey;
                  return (
                    <div className="discovered-row" key={svc.ski || svc.name}>
                      <div className="discovered-info">
                        <div className="discovered-name">
                          <strong>{svc.name || 'Unknown EEBUS Device'}</strong>
                          <span className="discovered-meta">
                            {[svc.brand, svc.model, svc.type].filter(Boolean).join(' · ') || 'EEBUS peer'}
                          </span>
                        </div>
                        <code className="discovered-ski">{svc.ski || '—'}</code>
                      </div>
                      <button
                        type="button"
                        className={`btn btn-sm ${isConnected ? 'btn-copied' : ''}`}
                        onClick={() => onPairService(svc)}
                        disabled={!svc.ski || isBusy}
                      >
                        {isBusy ? 'Connecting…' : isConnected ? 'Connected' : 'Pair / Connect'}
                      </button>
                    </div>
                  );
                })}
              </div>
              {pairFeedback && (
                <div className={`pair-feedback ${pairFeedback.ok ? 'pair-feedback-ok' : 'pair-feedback-err'}`}>
                  {pairFeedback.text}
                </div>
              )}
            </div>
          )}
        </>
      )}
    </section>
  );
}
