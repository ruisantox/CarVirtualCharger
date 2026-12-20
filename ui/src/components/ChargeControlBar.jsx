import React from 'react';

export default function ChargeControlBar({
  telemetry,
  providerDisplayName,
  victronControlEnabled,
  chargeBusy,
  chargeError,
  victronCtrlBusy,
  victronCtrlError,
  onSetCharge,
  onToggleVictronControl,
}) {
  return (
    <section className="panel charge-control-bar" aria-label="Home Charging Control">
      <div className="charge-control-info">
        <div className="section-label">Home Session (No GPS) &amp; Controller Mode</div>
        <div className="charge-control-title-row">
          <strong>
            {telemetry.home_charging_active
              ? 'Charging at Home'
              : telemetry.manual_home_charge
                ? 'At Home (Paused / Waiting)'
                : 'Not Marked at Home'}
          </strong>
          <span
            className={`status-badge ${
              telemetry.home_charging_active
                ? 'badge-ok'
                : telemetry.manual_home_charge
                  ? 'badge-info'
                  : 'badge-muted'
            }`}
          >
            <span className="dot" />
            <span>{telemetry.manual_home_charge ? 'At Home: ON' : 'At Home: OFF'}</span>
          </span>
          <span
            className={`status-badge ${
              victronControlEnabled ? 'badge-info' : 'badge-warn'
            }`}
          >
            <span className="dot" />
            <span>
              {victronControlEnabled ? 'Victron ESS Control: ON' : 'External Controlled'}
            </span>
          </span>
        </div>
        <p className="charge-control-desc">
          Press <strong>Charge</strong> when plugged in at home (no GPS needed). If an
          external controller pauses charging, the home session stays armed until you press{' '}
          <strong>Off</strong>. Victron GX always sees the charger regardless of mode.
        </p>
        <div className="victron-ref-box">
          <strong>Victron ESS Reference:</strong>{' '}
          {victronControlEnabled
            ? `Victron ESS control enabled — monitoring Car API (read-only on ${providerDisplayName}).`
            : 'Default is External Controlled (e.g. Frank Energie). '}
          {typeof telemetry.last_victron_limit_w === 'number'
            ? `Last GX limit: ${Math.round(telemetry.last_victron_limit_w)} W.`
            : 'When enabled in the future, Victron ESS would send power/current limits (0 W to pause, min–max W to charge).'}
          {telemetry.last_victron_command_note ? ` ${telemetry.last_victron_command_note}` : ''}
        </div>
        {chargeError && <span className="poll-error">{chargeError}</span>}
        {victronCtrlError && <span className="poll-error">{victronCtrlError}</span>}
      </div>
      <div className="charge-control-actions">
        <div className="charge-btn-pair">
          <button
            type="button"
            id="charge-on-button"
            className={`btn btn-charge ${telemetry.manual_home_charge ? 'btn-charge-active' : ''}`}
            onClick={() => onSetCharge(true)}
            disabled={chargeBusy || Boolean(telemetry.manual_home_charge)}
          >
            {chargeBusy && !telemetry.manual_home_charge ? 'Updating…' : 'Charge'}
          </button>
          <button
            type="button"
            id="charge-off-button"
            className={`btn btn-charge-off ${!telemetry.manual_home_charge ? 'btn-charge-off-active' : ''}`}
            onClick={() => onSetCharge(false)}
            disabled={chargeBusy || !telemetry.manual_home_charge}
          >
            {chargeBusy && telemetry.manual_home_charge ? 'Updating…' : 'Off'}
          </button>
        </div>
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
              : 'Controller: External (Default)'}
        </button>
      </div>
    </section>
  );
}
