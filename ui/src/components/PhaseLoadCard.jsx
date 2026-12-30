import React from 'react';

const PHASES = [
  { key: 'a', label: 'L1' },
  { key: 'b', label: 'L2' },
  { key: 'c', label: 'L3' },
];

const SINE_PATH =
  'M0,11 Q6,2 12,11 T24,11 T36,11 T48,11 T60,11 T72,11 T84,11 T96,11 T108,11 T120,11 T132,11';
const FLAT_PATH = 'M0,11 L132,11';

export default function PhaseLoadCard({
  telemetry,
  activePhases,
  phasesBusy,
  phasesFeedback,
  onTogglePhase,
}) {
  const selected =
    Array.isArray(activePhases) && activePhases.length > 0 ? activePhases : ['a', 'b', 'c'];
  const selectedLabels = selected
    .map((p) => (p === 'a' ? 'L1' : p === 'b' ? 'L2' : p === 'c' ? 'L3' : p))
    .join(', ');

  const phasePowers = telemetry.phase_powers_w || {};
  const phaseCurrents = telemetry.phase_currents_a || {};
  const phaseVoltages = telemetry.phase_voltages_v || {};

  return (
    <section className="panel card-block phase-card" aria-label="Phase Load Routing">
      <div className="card-head">
        <div>
          <h3 className="card-title">Phase Load Routing</h3>
          <p className="card-sub">Click L1 / L2 / L3 to route Car API power to your wired phase(s)</p>
        </div>
        <span className="card-sub mono">Active: {selectedLabels}</span>
      </div>

      <div className="phase-list">
        {PHASES.map((phase) => {
          const checked = selected.includes(phase.key);
          const watts = Math.round(Number(phasePowers[phase.key]) || 0);
          const amps = Number(phaseCurrents[phase.key]) || 0;
          const volts = Math.round(Number(phaseVoltages[phase.key]) || 0);
          const waveActive = checked && watts > 0;
          const barPct = Math.min(100, (amps / 16) * 100);

          return (
            <label
              key={phase.key}
              htmlFor={`phase-card-${phase.label.toLowerCase()}`}
              className={`phase-load-row ${checked ? 'selected' : ''}`}
            >
              <input
                id={`phase-card-${phase.label.toLowerCase()}`}
                type="checkbox"
                className="sr-only"
                checked={checked}
                disabled={phasesBusy}
                onChange={() => onTogglePhase(phase.key)}
              />
              <span className="phase-name-wrap">
                <span className="phase-check-box" aria-hidden="true">
                  {checked ? '✓' : ''}
                </span>
                <span>{phase.label}</span>
              </span>

              <svg viewBox="0 0 82 22" className="ac-wave-wrap" aria-hidden="true">
                <path
                  d={waveActive ? SINE_PATH : FLAT_PATH}
                  fill="none"
                  stroke={waveActive ? 'var(--ok)' : 'var(--text-muted)'}
                  strokeWidth="1.8"
                  strokeLinecap="round"
                  opacity={waveActive ? 1 : 0.45}
                  className={waveActive ? 'ac-wave-anim' : ''}
                />
              </svg>

              <span className="phase-bar-track" aria-hidden="true">
                <span
                  className={`phase-bar-fill ${waveActive ? '' : 'idle'}`}
                  style={{ width: `${barPct.toFixed(1)}%` }}
                />
              </span>

              <span className="phase-readout mono">
                <strong>{watts.toLocaleString()} W</strong>
                <span>
                  {amps.toFixed(1)} A · {volts} V
                </span>
              </span>
            </label>
          );
        })}
      </div>

      <div className="phase-note">
        <span>Scale: 0 – 16 A per phase (230 V nominal)</span>
        <span>
          {selected.length === 1
            ? `All car power routed to ${selectedLabels}`
            : `Split evenly across ${selectedLabels}`}
        </span>
      </div>

      {phasesFeedback && (
        <div
          className={`pair-feedback ${phasesFeedback.ok ? 'pair-feedback-ok' : 'pair-feedback-err'}`}
          style={{ marginTop: 10 }}
        >
          {phasesFeedback.text}
        </div>
      )}
    </section>
  );
}
