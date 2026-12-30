import React, { useMemo, useState } from 'react';
import { isHomeSession } from '../utils/formatters.js';

function localDayKey(date) {
  const y = date.getFullYear();
  const m = String(date.getMonth() + 1).padStart(2, '0');
  const d = String(date.getDate()).padStart(2, '0');
  return `${y}-${m}-${d}`;
}

export function WeeklyEnergyChart({ sessions }) {
  const [tip, setTip] = useState(null);

  const { days, maxKwh, hasEnergy } = useMemo(() => {
    const today = new Date();
    today.setHours(0, 0, 0, 0);
    const buckets = [];
    const map = new Map();
    for (let i = 6; i >= 0; i--) {
      const dt = new Date(today);
      dt.setDate(today.getDate() - i);
      const key = localDayKey(dt);
      const label =
        i === 0
          ? 'Today'
          : dt.toLocaleDateString([], { weekday: 'short' });
      const item = { key, label, home: 0, away: 0 };
      buckets.push(item);
      map.set(key, item);
    }

    for (const sess of sessions || []) {
      if (!sess?.started_at) continue;
      const dt = new Date(sess.started_at);
      if (Number.isNaN(dt.getTime())) continue;
      const bucket = map.get(localDayKey(dt));
      if (!bucket) continue;
      const kwh = (Number(sess.energy_wh) || 0) / 1000;
      if (isHomeSession(sess)) bucket.home += kwh;
      else bucket.away += kwh;
    }

    const rawMax = buckets.reduce((acc, d) => Math.max(acc, d.home + d.away), 0);
    return {
      days: buckets,
      maxKwh: rawMax > 0 ? Math.max(10, Math.ceil((rawMax * 1.15) / 5) * 5) : 10,
      hasEnergy: rawMax > 0,
    };
  }, [sessions]);

  const W = 820;
  const H = 185;
  const P = { top: 18, right: 18, bottom: 28, left: 48 };
  const iw = W - P.left - P.right;
  const ih = H - P.top - P.bottom;
  const step = iw / days.length;
  const barW = Math.min(48, step * 0.48);

  return (
    <section className="panel card-block" aria-label="Last 7 Days Charging Energy">
      <div className="card-head">
        <div>
          <h3 className="card-title">Last 7 Days Energy</h3>
          <p className="card-sub">Daily Home vs. Away totals from recorded sessions</p>
        </div>
        <div className="legend">
          <span className="legend-item">
            <span className="legend-dot" />
            <span>Home</span>
          </span>
          <span className="legend-item">
            <span className="legend-dot sand" />
            <span>Away</span>
          </span>
        </div>
      </div>

      {!hasEnergy ? (
        <div className="chart-empty-calm">
          No charging energy recorded in the last 7 days yet. Completed and live sessions will appear here automatically.
        </div>
      ) : (
        <div className="chart-shell">
          <svg viewBox={`0 0 ${W} ${H}`} className="svg-fluid" role="img" aria-label="7-day stacked charging energy bar chart">
            {[0, 0.5, 1].map((frac) => {
              const y = P.top + ih * (1 - frac);
              return (
                <g key={frac}>
                  <line x1={P.left} x2={W - P.right} y1={y} y2={y} className="chart-grid-line" />
                  <text x={P.left - 8} y={y + 4} textAnchor="end" className="chart-axis-label">
                    {Math.round(maxKwh * frac)} kWh
                  </text>
                </g>
              );
            })}

            {days.map((d, i) => {
              const cx = P.left + step * i + step / 2;
              const x = cx - barW / 2;
              const homeH = (d.home / maxKwh) * ih;
              const awayH = (d.away / maxKwh) * ih;
              const homeY = P.top + ih - homeH;
              const awayY = homeY - awayH - (d.home > 0 && d.away > 0 ? 2 : 0);
              const pctX = (cx / W) * 100;

              return (
                <g key={d.key}>
                  {d.home > 0 && (
                    <rect
                      x={x}
                      y={homeY}
                      width={barW}
                      height={homeH}
                      rx={d.away > 0 ? 2 : 6}
                      fill="var(--ok)"
                      className="energy-bar"
                      style={{ animationDelay: `${i * 50}ms` }}
                      onMouseEnter={() =>
                        setTip({ title: `${d.label} · Home`, val: `${d.home.toFixed(2)} kWh`, color: 'var(--ok)', pctX })
                      }
                      onMouseLeave={() => setTip(null)}
                    />
                  )}
                  {d.away > 0 && (
                    <rect
                      x={x}
                      y={awayY}
                      width={barW}
                      height={awayH}
                      rx={6}
                      fill="var(--accent2)"
                      className="energy-bar"
                      style={{ animationDelay: `${i * 50 + 35}ms` }}
                      onMouseEnter={() =>
                        setTip({ title: `${d.label} · Away`, val: `${d.away.toFixed(2)} kWh`, color: 'var(--accent2)', pctX })
                      }
                      onMouseLeave={() => setTip(null)}
                    />
                  )}
                  <text
                    x={cx}
                    y={H - 8}
                    textAnchor="middle"
                    className={`chart-axis-label ${d.label === 'Today' ? 'is-today' : ''}`}
                  >
                    {d.label}
                  </text>
                </g>
              );
            })}
          </svg>

          {tip && (
            <div
              className="chart-tooltip"
              style={{
                left: tip.pctX > 72 ? `calc(${tip.pctX}% - 144px)` : `calc(${tip.pctX}% + 10px)`,
              }}
            >
              <div className="chart-tooltip-time">{tip.title}</div>
              <strong className="mono" style={{ color: tip.color }}>{tip.val}</strong>
            </div>
          )}
        </div>
      )}
    </section>
  );
}

export function MonthlyEnergyChart({ groupedSessions, sessionLocFilter }) {
  const [tip, setTip] = useState(null);

  const months = useMemo(() => {
    const valid = (groupedSessions || [])
      .filter((g) => g && g.key !== 'unknown')
      .slice()
      .sort((a, b) => a.key.localeCompare(b.key))
      .slice(-12);
    return valid.map((g) => ({
      key: g.key,
      label: g.label.split(' ')[0].slice(0, 3),
      fullLabel: g.label,
      home: (Number(g.homeWh) || 0) / 1000,
      away: (Number(g.awayWh) || 0) / 1000,
    }));
  }, [groupedSessions]);

  const showHome = sessionLocFilter === 'all' || sessionLocFilter === 'home';
  const showAway = sessionLocFilter === 'all' || sessionLocFilter === 'away';

  const rawMax = months.reduce((acc, m) => {
    const h = showHome ? m.home : 0;
    const a = showAway ? m.away : 0;
    return Math.max(acc, h, a);
  }, 0);
  const maxVal = rawMax > 0 ? Math.max(10, Math.ceil((rawMax * 1.15) / 5) * 5) : 10;

  const W = 560;
  const H = 205;
  const P = { top: 18, right: 16, bottom: 28, left: 42 };
  const iw = W - P.left - P.right;
  const ih = H - P.top - P.bottom;
  const step = months.length > 0 ? iw / months.length : iw;

  return (
    <section className="panel card-block" aria-label="Monthly Charging Energy Chart">
      <div className="card-head">
        <div>
          <h3 className="card-title">Monthly Charging Energy</h3>
          <p className="card-sub">Home vs. Away breakdown (kWh)</p>
        </div>
        <div className="legend">
          {showHome && (
            <span className="legend-item">
              <span className="legend-dot" />
              <span>Home</span>
            </span>
          )}
          {showAway && (
            <span className="legend-item">
              <span className="legend-dot sand" />
              <span>Away</span>
            </span>
          )}
        </div>
      </div>

      {months.length === 0 ? (
        <div className="chart-empty-calm">No monthly session data matches the current filters.</div>
      ) : (
        <div className="chart-shell">
          <svg viewBox={`0 0 ${W} ${H}`} className="svg-fluid" role="img" aria-label="Monthly grouped charging energy bar chart">
            {[0, 0.5, 1].map((frac) => {
              const y = P.top + ih * (1 - frac);
              return (
                <g key={frac}>
                  <line x1={P.left} x2={W - P.right} y1={y} y2={y} className="chart-grid-line" />
                  <text x={P.left - 8} y={y + 4} textAnchor="end" className="chart-axis-label">
                    {Math.round(maxVal * frac)}
                  </text>
                </g>
              );
            })}

            {months.map((m, i) => {
              const cx = P.left + step * i + step / 2;
              const bw = Math.min(26, showHome && showAway ? step * 0.28 : step * 0.42);
              const pctX = (cx / W) * 100;
              const hH = (m.home / maxVal) * ih;
              const aH = (m.away / maxVal) * ih;

              return (
                <g key={m.key}>
                  {showHome && m.home > 0 && (
                    <rect
                      x={showAway ? cx - bw - 2 : cx - bw / 2}
                      y={P.top + ih - hH}
                      width={bw}
                      height={hH}
                      rx={4}
                      fill="var(--ok)"
                      className="energy-bar"
                      style={{ animationDelay: `${i * 45}ms` }}
                      onMouseEnter={() =>
                        setTip({ title: `${m.fullLabel} · Home`, val: `${m.home.toFixed(1)} kWh`, color: 'var(--ok)', pctX })
                      }
                      onMouseLeave={() => setTip(null)}
                    />
                  )}
                  {showAway && m.away > 0 && (
                    <rect
                      x={showHome ? cx + 2 : cx - bw / 2}
                      y={P.top + ih - aH}
                      width={bw}
                      height={aH}
                      rx={4}
                      fill="var(--accent2)"
                      className="energy-bar"
                      style={{ animationDelay: `${i * 45 + 35}ms` }}
                      onMouseEnter={() =>
                        setTip({ title: `${m.fullLabel} · Away`, val: `${m.away.toFixed(1)} kWh`, color: 'var(--accent2)', pctX })
                      }
                      onMouseLeave={() => setTip(null)}
                    />
                  )}
                  <text x={cx} y={H - 8} textAnchor="middle" className="chart-axis-label">
                    {m.label}
                  </text>
                </g>
              );
            })}
          </svg>

          {tip && (
            <div
              className="chart-tooltip"
              style={{
                left: tip.pctX > 66 ? `calc(${tip.pctX}% - 144px)` : `calc(${tip.pctX}% + 10px)`,
              }}
            >
              <div className="chart-tooltip-time">{tip.title}</div>
              <strong className="mono" style={{ color: tip.color }}>{tip.val}</strong>
            </div>
          )}
        </div>
      )}
    </section>
  );
}

export function HomeAwayDonut({ sessionSummary }) {
  const r = 68;
  const circ = 2 * Math.PI * r;
  const total = Number(sessionSummary?.totalKWh) || 0;
  const home = Number(sessionSummary?.homeKWh) || 0;
  const away = Number(sessionSummary?.awayKWh) || 0;
  const homeShare = total > 0 ? Math.min(1, Math.max(0, home / total)) : 0;
  const awayShare = total > 0 ? Math.min(1, Math.max(0, away / total)) : 0;
  const homeLen = circ * homeShare;
  const awayLen = circ * awayShare;

  return (
    <section className="panel card-block" aria-label="Home vs Away Energy Split">
      <div className="card-head">
        <h3 className="card-title">Home vs. Away Split</h3>
        <span className="card-sub mono">{total.toFixed(1)} kWh</span>
      </div>

      <div className="donut-wrap">
        <div className="donut-svg-box">
          <svg viewBox="0 0 180 180" className="svg-fluid" role="img" aria-label={`Home share ${sessionSummary?.homeSharePct || 0} percent`}>
            <circle cx="90" cy="90" r={r} fill="none" stroke="var(--track)" strokeWidth="16" />
            {homeLen > 0 && (
              <circle
                className="donut-seg"
                cx="90"
                cy="90"
                r={r}
                fill="none"
                stroke="var(--ok)"
                strokeWidth="16"
                strokeDasharray={`${homeLen.toFixed(2)} ${circ.toFixed(2)}`}
                strokeDashoffset="0"
                transform="rotate(-90 90 90)"
              />
            )}
            {awayLen > 0 && (
              <circle
                className="donut-seg"
                cx="90"
                cy="90"
                r={r}
                fill="none"
                stroke="var(--accent2)"
                strokeWidth="16"
                strokeDasharray={`${Math.max(0, awayLen - (homeLen > 0 ? 2 : 0)).toFixed(2)} ${circ.toFixed(2)}`}
                strokeDashoffset={(-homeLen - (homeLen > 0 ? 2 : 0)).toFixed(2)}
                transform="rotate(-90 90 90)"
              />
            )}
          </svg>
          <div className="donut-center">
            <div className="donut-total tabular">{sessionSummary?.homeSharePct || 0}%</div>
            <div className="donut-label">Home Share</div>
          </div>
        </div>

        <div className="donut-legend mono">
          <div className="donut-legend-row">
            <span className="legend-item">
              <span className="legend-dot" />
              <span>Home ({sessionSummary?.homeCount || 0})</span>
            </span>
            <strong>{home.toFixed(1)} kWh</strong>
          </div>
          <div className="donut-legend-row">
            <span className="legend-item">
              <span className="legend-dot sand" />
              <span>Away ({sessionSummary?.awayCount || 0})</span>
            </span>
            <strong>{away.toFixed(1)} kWh</strong>
          </div>
        </div>
      </div>
    </section>
  );
}
