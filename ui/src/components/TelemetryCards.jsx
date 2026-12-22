import React from 'react';
import { formatPowerSource, formatTime } from '../utils/formatters.js';

export default function TelemetryCards({
  telemetry,
  phase2,
  providerDisplayName,
  pollBusy,
  onPollNow,
}) {
  const totalEnergyKWh = ((telemetry.total_energy_wh || 0) / 1000).toFixed(2);
  const sessionEnergyKWh = ((telemetry.session_energy_wh || 0) / 1000).toFixed(2);
  const powerW = Math.round(telemetry.power_w || 0);
  const powerSourceLabel = formatPowerSource(telemetry.power_source);

  const hasSoc = typeof telemetry.soc_percent === 'number';
  const socValue = hasSoc ? Math.max(0, Math.min(100, telemetry.soc_percent)) : null;

  const carStatusLabel = telemetry.home_charging_active
    ? 'Charging (Home)'
    : telemetry.public_charger_ignored
      ? 'Away / Public Charger'
      : telemetry.car_connected
        ? 'Connected (Idle)'
        : 'Disconnected';

  return (
    <section className="telemetry-grid" aria-label="Live Telemetry">
      <article className="panel metric-card">
        <div className="metric-header">
          <span className="metric-title">Current Power</span>
          <span
            className={`status-badge ${
              telemetry.home_charging_active ? 'badge-ok' : 'badge-muted'
            }`}
          >
            <span className="dot" />
            <span>{telemetry.home_charging_active ? 'Active' : 'Standby'}</span>
          </span>
        </div>
        <div className="metric-value" id="metric-power-w">
          {powerW}
          <span className="metric-unit">W</span>
        </div>
        <div className="metric-sub">
          <span>{telemetry.operating_label || 'Standby'}</span>
          {powerSourceLabel && <span>Source: {powerSourceLabel}</span>}
          {telemetry.power_source && telemetry.power_source !== 'none' && telemetry.power_source !== 'meter' && (
            <span className="oauth-meta">Power at the car (not grid/wallbox)</span>
          )}
          {telemetry.phase_powers_w && (
            <div className="phase-breakdown">
              <span>L1 {Math.round(telemetry.phase_powers_w.a || 0)}W</span>
              <span>L2 {Math.round(telemetry.phase_powers_w.b || 0)}W</span>
              <span>L3 {Math.round(telemetry.phase_powers_w.c || 0)}W</span>
            </div>
          )}
          {telemetry.phase_currents_a && (
            <div className="phase-breakdown">
              <span>L1 {(telemetry.phase_currents_a.a || 0).toFixed(1)}A</span>
              <span>L2 {(telemetry.phase_currents_a.b || 0).toFixed(1)}A</span>
              <span>L3 {(telemetry.phase_currents_a.c || 0).toFixed(1)}A</span>
            </div>
          )}
        </div>
      </article>

      <article className="panel metric-card">
        <div className="metric-header">
          <span className="metric-title">Energy Counter</span>
          <span className="status-badge badge-info">
            <span className="dot" />
            <span>kWh</span>
          </span>
        </div>
        <div className="metric-value" id="metric-energy-kwh">
          {totalEnergyKWh}
          <span className="metric-unit">kWh</span>
        </div>
        <div className="metric-sub">
          <span>Session: {sessionEnergyKWh} kWh</span>
        </div>
      </article>

      <article className="panel metric-card">
        <div className="metric-header">
          <span className="metric-title">Car Connection</span>
          <span
            className={`status-badge ${
              telemetry.home_charging_active
                ? 'badge-ok'
                : telemetry.car_connected
                  ? 'badge-info'
                  : 'badge-muted'
            }`}
          >
            <span className="dot" />
            <span>{telemetry.car_connected ? 'Plugged' : 'Unplugged'}</span>
          </span>
        </div>
        <div className="metric-value value-sm" id="metric-car-status">
          {carStatusLabel}
        </div>
        <div className="metric-sub">
          <span>
            Car state ({providerDisplayName}): {telemetry.charger_connection_status || 'N/A'} /{' '}
            {telemetry.charging_status || 'N/A'}
          </span>
          <span>
            Car poll: {formatTime(telemetry.last_volvo_poll_at)}
            {telemetry.car_poll_mode
              ? ` (${telemetry.car_poll_mode}${telemetry.car_poll_mode === 'idle' ? ' · 15m' : telemetry.car_poll_mode === 'charging' ? ' · 20s' : ''})`
              : ''}
          </span>
          <button
            type="button"
            id="poll-car-now-button"
            className="btn btn-sm"
            onClick={onPollNow}
            disabled={pollBusy || !phase2?.enabled}
          >
            {pollBusy ? 'Polling…' : 'Poll Car Now'}
          </button>
          {telemetry.last_volvo_error && (
            <span className="poll-error">{telemetry.last_volvo_error}</span>
          )}
        </div>
      </article>

      <article className="panel metric-card">
        <div className="metric-header">
          <span className="metric-title">Car Battery SoC</span>
          <span className={`status-badge ${hasSoc ? 'badge-ok' : 'badge-muted'}`}>
            <span className="dot" />
            <span>{hasSoc ? 'Live' : 'No Data'}</span>
          </span>
        </div>
        <div className="metric-value" id="metric-soc-percent">
          {hasSoc ? `${socValue.toFixed(0)}` : '—'}
          {hasSoc && <span className="metric-unit">%</span>}
        </div>
        <div className="metric-sub">
          <div className="soc-bar-track" aria-hidden="true">
            <div
              className={`soc-bar-fill ${hasSoc && socValue < 20 ? 'soc-low' : ''}`}
              style={{ width: `${hasSoc ? socValue : 0}%` }}
            />
          </div>
          <span>
            {typeof telemetry.electric_range_km === 'number'
              ? `Est. range: ${telemetry.electric_range_km} km`
              : phase2?.enabled
                ? 'Awaiting car state'
                : `Car module disabled (${providerDisplayName})`}
          </span>
          {typeof telemetry.target_soc_percent === 'number' && (
            <span>Target SoC: {telemetry.target_soc_percent}%</span>
          )}
          {typeof telemetry.estimated_charge_minutes === 'number' && (
            <span>ETA: {telemetry.estimated_charge_minutes} min</span>
          )}
        </div>
      </article>
    </section>
  );
}
