import React from 'react';
import { formatPowerSource } from '../utils/formatters.js';

const RADIAL_LEN = 335.1;
const PHASE_LABELS = { a: 'L1', b: 'L2', c: 'L3' };

function formatPowerKw(watts) {
  return ((Number(watts) || 0) / 1000).toFixed(2);
}

export default function HeroFlowCard({
  telemetry,
  eebus,
  phase2,
  providerDisplayName,
  activePhases,
  victronControlEnabled,
  chargeBusy,
  chargeError,
  victronCtrlBusy,
  victronCtrlError,
  pollBusy,
  onSetCharge,
  onToggleVictronControl,
  onPollNow,
}) {
  const powerW = Math.round(telemetry.power_w || 0);
  const maxPowerW = Math.max(11000, Math.ceil(powerW / 1000) * 1000);
  const fraction = Math.min(1, Math.max(0, powerW / maxPowerW));
  const isCharging = Boolean(telemetry.home_charging_active);
  const isDerivedPower =
    Boolean(telemetry.power_source) &&
    telemetry.power_source !== 'none' &&
    telemetry.power_source !== 'meter';

  const selectedPhases =
    Array.isArray(activePhases) && activePhases.length > 0 ? activePhases : ['a', 'b', 'c'];
  const phaseStr = selectedPhases.map((p) => PHASE_LABELS[p] || p).join('+');
  const phaseText = selectedPhases.map((p) => PHASE_LABELS[p] || p).join(', ');

  const phaseCurrents = telemetry.phase_currents_a || {};
  const maxPhaseA = Math.max(
    Number(phaseCurrents.a) || 0,
    Number(phaseCurrents.b) || 0,
    Number(phaseCurrents.c) || 0
  );
  const totalA =
    (Number(phaseCurrents.a) || 0) +
    (Number(phaseCurrents.b) || 0) +
    (Number(phaseCurrents.c) || 0);

  const hasSoc = typeof telemetry.soc_percent === 'number';
  const socLabel = hasSoc ? `${Math.round(telemetry.soc_percent)}% SoC` : 'No SoC';
  const powerSourceLabel = formatPowerSource(telemetry.power_source);

  const statusEyebrow = isCharging
    ? `Charging at Home · ${providerDisplayName}`
    : telemetry.public_charger_ignored
      ? 'Away / Public Charger Detected'
      : telemetry.car_connected
        ? `Connected (Idle) · ${providerDisplayName}`
        : 'Standby · Disconnected';

  const headline = isCharging
    ? 'Active Home Session'
    : telemetry.manual_home_charge
      ? 'At Home (Paused / Waiting)'
      : 'Not Marked at Home';

  const pairingShort =
    eebus.pairing_state === 'connected'
      ? 'Paired'
      : eebus.pairing_state === 'paired_disconnected'
        ? 'Offline'
        : 'Waiting';

  const maxLabelKw = `${(maxPowerW / 1000).toFixed(0)}kW`;
  const midLabelKw = `${(maxPowerW / 2000).toFixed(1)}k`;

  const currentHint = isCharging
    ? selectedPhases.length === 1
      ? `${maxPhaseA.toFixed(1)} A on ${phaseStr}`
      : `${totalA.toFixed(1)} A total`
    : 'Standby';

  return (
    <section className="panel hero-flow-card" aria-label="Live Power and Home Charging Control">
      {/* Left: Animated SVG Radial Power Arc */}
      <div className="radial-wrap">
        <svg viewBox="0 0 220 186" className="svg-fluid" role="img" aria-label={`Live power ${powerW} watts`}>
          <path
            className={`radial-halo ${isCharging ? '' : 'paused'}`}
            d="M 40.72 148 A 80 80 0 1 1 179.28 148"
            fill="none"
            stroke="var(--ok)"
            strokeWidth="14"
            strokeLinecap="round"
          />
          <path
            d="M 40.72 148 A 80 80 0 1 1 179.28 148"
            fill="none"
            stroke="var(--track)"
            strokeWidth="10"
            strokeLinecap="round"
          />
          <path
            className="radial-arc-progress"
            d="M 40.72 148 A 80 80 0 1 1 179.28 148"
            fill="none"
            stroke={isCharging ? 'var(--ok)' : 'var(--accent2)'}
            strokeWidth="10"
            strokeLinecap="round"
            strokeDasharray={RADIAL_LEN}
            strokeDashoffset={(RADIAL_LEN * (1 - fraction)).toFixed(2)}
          />
          <text x="27" y="168" className="chart-axis-label">0</text>
          <text x="110" y="18" textAnchor="middle" className="chart-axis-label">{midLabelKw}</text>
          <text x="193" y="168" textAnchor="end" className="chart-axis-label">{maxLabelKw}</text>
        </svg>
        <div className="radial-center">
          <div className="radial-power tabular" id="metric-power-w">
            {powerW.toLocaleString()}
            <span className="radial-power-unit">W</span>
          </div>
          <div className="radial-sub mono">{currentHint}</div>
          <div className="radial-cap">
            {Math.round(fraction * 100)}% of {maxLabelKw}
          </div>
        </div>
      </div>

      {/* Center: Status + Animated Energy Flow Conduit */}
      <div className="hero-middle">
        <div className="hero-heading-group">
          <div className={`hero-eyebrow ${isCharging ? '' : 'idle'}`}>
            <span className="dot" />
            <span>{statusEyebrow}</span>
          </div>
          <h2 className="hero-headline">{headline}</h2>
          <p className="hero-sub">
            {telemetry.operating_label || 'Standby'} · Routed to {phaseText}
            {powerSourceLabel ? ` · ${powerSourceLabel}` : ''}
          </p>
        </div>

        <div className="conduit-wrap" aria-label={`Power flow from ${providerDisplayName} through bridge to Victron GX`}>
          <svg viewBox="0 0 460 60" className="svg-fluid">
            <line x1="96" y1="30" x2="176" y2="30" stroke="var(--track)" strokeWidth="2.5" strokeLinecap="round" />
            <line x1="284" y1="30" x2="364" y2="30" stroke="var(--track)" strokeWidth="2.5" strokeLinecap="round" />
            <line
              className={`conduit-flow-line ${isCharging ? '' : 'paused'}`}
              x1="96"
              y1="30"
              x2="176"
              y2="30"
              stroke={isCharging ? 'var(--ok)' : 'var(--text-muted)'}
              strokeWidth="2.5"
              strokeLinecap="round"
            />
            <line
              className={`conduit-flow-line ${isCharging ? '' : 'paused'}`}
              x1="284"
              y1="30"
              x2="364"
              y2="30"
              stroke={isCharging ? 'var(--ok)' : 'var(--text-muted)'}
              strokeWidth="2.5"
              strokeLinecap="round"
            />
            <polyline
              points="169,25 177,30 169,35"
              fill="none"
              stroke={isCharging ? 'var(--ok)' : 'var(--text-muted)'}
              strokeWidth="1.8"
              strokeLinecap="round"
              strokeLinejoin="round"
            />
            <polyline
              points="357,25 365,30 357,35"
              fill="none"
              stroke={isCharging ? 'var(--ok)' : 'var(--text-muted)'}
              strokeWidth="1.8"
              strokeLinecap="round"
              strokeLinejoin="round"
            />

            <rect x="4" y="10" width="90" height="40" rx="10" fill="var(--bg-surface)" stroke="var(--accent2-line)" />
            <text x="49" y="27" textAnchor="middle" className="conduit-node-title">{providerDisplayName}</text>
            <text x="49" y="41" textAnchor="middle" className="conduit-node-sub mono" style={{ fill: 'var(--accent2)' }}>{socLabel}</text>

            <rect
              x="178"
              y="8"
              width="104"
              height="44"
              rx="11"
              fill="var(--bg-elevated)"
              stroke={isCharging ? 'var(--ok-line)' : 'var(--border-strong)'}
            />
            <text
              x="230"
              y="27"
              textAnchor="middle"
              className="conduit-node-title mono"
              style={{ fill: isCharging ? 'var(--ok)' : 'var(--accent2)' }}
            >
              {formatPowerKw(powerW)} kW
            </text>
            <text x="230" y="42" textAnchor="middle" className="conduit-node-sub mono">
              Bridge · {phaseStr}
            </text>

            <rect x="366" y="10" width="90" height="40" rx="10" fill="var(--bg-surface)" stroke={eebus.pairing_state === 'connected' ? 'var(--ok-line)' : 'var(--border-strong)'} />
            <text x="411" y="27" textAnchor="middle" className="conduit-node-title">Victron GX</text>
            <text x="411" y="41" textAnchor="middle" className="conduit-node-sub mono">{pairingShort}</text>
          </svg>
        </div>

        <div className="hero-meta-note">
          {isDerivedPower && (
            <span className="hero-derived-tag">Power at the car — not grid/wallbox</span>
          )}
          <span className="hero-ess-ref">
            {victronControlEnabled
              ? `Victron ESS control ON (read-only on ${providerDisplayName}).`
              : 'External Controlled (default).'}
            {typeof telemetry.last_victron_limit_w === 'number'
              ? ` Last GX limit: ${Math.round(telemetry.last_victron_limit_w)} W.`
              : ''}
            {telemetry.last_victron_command_note ? ` ${telemetry.last_victron_command_note}` : ''}
          </span>
        </div>
      </div>

      {/* Right: Home Charge Segmented Buttons + Controller + Poll */}
      <div className="hero-actions">
        <div className="hero-charge-group" role="group" aria-label="Manual home charging control">
          <button
            type="button"
            id="charge-on-button"
            className={`btn btn-hero-seg ${telemetry.manual_home_charge ? 'is-charge-on' : ''}`}
            onClick={() => onSetCharge(true)}
            disabled={chargeBusy || Boolean(telemetry.manual_home_charge)}
          >
            {chargeBusy && !telemetry.manual_home_charge ? 'Updating…' : 'Charge'}
          </button>
          <button
            type="button"
            id="charge-off-button"
            className={`btn btn-hero-seg ${!telemetry.manual_home_charge ? 'is-charge-off' : ''}`}
            onClick={() => onSetCharge(false)}
            disabled={chargeBusy || !telemetry.manual_home_charge}
          >
            {chargeBusy && telemetry.manual_home_charge ? 'Updating…' : 'Off'}
          </button>
        </div>

        <div className="hero-secondary-btns">
          <button
            type="button"
            id="victron-control-button"
            className={`btn btn-sm ${victronControlEnabled ? 'btn-ctrl-on' : 'btn-ctrl-off'}`}
            onClick={onToggleVictronControl}
            disabled={victronCtrlBusy}
          >
            {victronCtrlBusy
              ? 'Updating…'
              : victronControlEnabled
                ? 'Controller: Victron ESS'
                : 'Controller: External'}
          </button>
          <button
            type="button"
            id="poll-car-now-button"
            className="btn btn-sm"
            onClick={onPollNow}
            disabled={pollBusy || !phase2?.enabled}
          >
            {pollBusy ? 'Polling…' : 'Poll Car Now'}
          </button>
        </div>

        <p className="hero-action-hint">
          Press <strong>Charge</strong> when plugged in at home (no GPS needed).
        </p>

        {chargeError && <div className="inline-error">{chargeError}</div>}
        {victronCtrlError && <div className="inline-error">{victronCtrlError}</div>}
        {telemetry.last_volvo_error && (
          <div className="inline-error">{telemetry.last_volvo_error}</div>
        )}
      </div>
    </section>
  );
}
