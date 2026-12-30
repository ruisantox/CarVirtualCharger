import React from 'react';

const RADIUS = 74;
const CX = 95;
const CY = 95;
const CIRC = 2 * Math.PI * RADIUS;

export default function BatterySocCard({ telemetry, phase2, providerDisplayName }) {
  const hasSoc = typeof telemetry.soc_percent === 'number';
  const socValue = hasSoc ? Math.max(0, Math.min(100, telemetry.soc_percent)) : 0;
  const dashOffset = CIRC * (1 - socValue / 100);
  const ringColor = hasSoc && socValue < 20 ? 'var(--accent2)' : 'var(--ok)';

  const hasTarget = typeof telemetry.target_soc_percent === 'number';
  const targetPct = hasTarget ? Math.max(0, Math.min(100, telemetry.target_soc_percent)) : null;
  let notch = null;
  if (hasTarget) {
    const rad = ((-90 + (targetPct / 100) * 360) * Math.PI) / 180;
    const x1 = CX + (RADIUS - 8) * Math.cos(rad);
    const y1 = CY + (RADIUS - 8) * Math.sin(rad);
    const x2 = CX + (RADIUS + 9) * Math.cos(rad);
    const y2 = CY + (RADIUS + 9) * Math.sin(rad);
    const tx = CX + (RADIUS + 20) * Math.cos(rad);
    const ty = CY + (RADIUS + 20) * Math.sin(rad);
    notch = { x1, y1, x2, y2, tx, ty };
  }

  const totalEnergyKWh = ((telemetry.total_energy_wh || 0) / 1000).toFixed(2);
  const sessionEnergyKWh = ((telemetry.session_energy_wh || 0) / 1000).toFixed(2);

  const carStatusLabel = telemetry.home_charging_active
    ? 'Charging (Home)'
    : telemetry.public_charger_ignored
      ? 'Away / Public'
      : telemetry.car_connected
        ? 'Connected (Idle)'
        : 'Disconnected';

  return (
    <section className="panel card-block soc-card" aria-label="Battery State of Charge">
      <div className="card-head" style={{ marginBottom: 4 }}>
        <h3 className="card-title">Battery State of Charge</h3>
        <span className="card-sub mono" style={{ color: hasTarget ? 'var(--accent2)' : 'var(--text-muted)' }}>
          {hasTarget ? `Target ${targetPct}%` : hasSoc ? 'Live' : 'No Data'}
        </span>
      </div>

      <div className="soc-ring-box">
        <svg viewBox="0 0 190 190" className="svg-fluid" role="img" aria-label={hasSoc ? `Battery ${socValue.toFixed(0)} percent` : 'No battery data'}>
          <circle cx={CX} cy={CY} r={RADIUS} fill="none" stroke="var(--track)" strokeWidth="12" />
          <circle
            className="soc-ring-progress"
            cx={CX}
            cy={CY}
            r={RADIUS}
            fill="none"
            stroke={ringColor}
            strokeWidth="12"
            strokeLinecap="round"
            strokeDasharray={CIRC.toFixed(2)}
            strokeDashoffset={hasSoc ? dashOffset.toFixed(2) : CIRC.toFixed(2)}
            transform={`rotate(-90 ${CX} ${CY})`}
          />
          {notch && (
            <g>
              <line
                x1={notch.x1}
                y1={notch.y1}
                x2={notch.x2}
                y2={notch.y2}
                stroke="var(--accent2)"
                strokeWidth="3.5"
                strokeLinecap="round"
              />
              <text
                x={notch.tx}
                y={notch.ty + 3}
                textAnchor="middle"
                className="chart-axis-label chart-label-soc"
              >
                {targetPct}%
              </text>
            </g>
          )}
        </svg>
        <div className="soc-ring-center">
          <div className="soc-ring-val tabular" id="metric-soc-percent">
            {hasSoc ? `${socValue.toFixed(0)}` : '—'}
            {hasSoc && <span className="soc-ring-unit">%</span>}
          </div>
          <div className="soc-ring-sub">
            {typeof telemetry.electric_range_km === 'number'
              ? `${telemetry.electric_range_km} km range`
              : phase2?.enabled
                ? 'Awaiting car state'
                : `${providerDisplayName} disabled`}
          </div>
        </div>
      </div>

      <div className="soc-metrics mono">
        <div className="soc-metric">
          <span>This Session</span>
          <strong>{sessionEnergyKWh} kWh</strong>
        </div>
        <div className="soc-metric">
          <span>Lifetime MPC</span>
          <strong id="metric-energy-kwh">{totalEnergyKWh} kWh</strong>
        </div>
        <div className="soc-metric">
          <span>Car Status</span>
          <strong id="metric-car-status">{carStatusLabel}</strong>
        </div>
        <div className="soc-metric">
          <span>{typeof telemetry.estimated_charge_minutes === 'number' ? 'ETA' : 'Car State'}</span>
          <strong>
            {typeof telemetry.estimated_charge_minutes === 'number'
              ? `${telemetry.estimated_charge_minutes} min`
              : `${telemetry.charger_connection_status || 'N/A'} / ${telemetry.charging_status || 'N/A'}`}
          </strong>
        </div>
      </div>
    </section>
  );
}
