import React, { useMemo, useState } from 'react';
import { formatPower, formatTime } from '../utils/formatters.js';

const WIDTH = 820;
const HEIGHT = 230;
const PAD = { top: 20, right: 54, bottom: 28, left: 54 };

function normalizeSamples(raw) {
  if (!Array.isArray(raw)) return [];
  return raw
    .map((s) => ({
      t: new Date(s.ts).getTime(),
      ts: s.ts,
      powerW: typeof s.power_w === 'number' ? Math.max(0, s.power_w) : 0,
      soc: typeof s.soc_percent === 'number' ? Math.max(0, Math.min(100, s.soc_percent)) : null,
    }))
    .filter((p) => !Number.isNaN(p.t))
    .sort((a, b) => a.t - b.t);
}

export default function LivePowerChart({
  telemetry,
  sessions,
  liveSamples,
  providerDisplayName,
}) {
  const [hoverIdx, setHoverIdx] = useState(null);

  const series = useMemo(() => {
    const activeSess = (sessions || []).find(
      (s) => s && s.active && Array.isArray(s.samples) && s.samples.length >= 2
    );
    if (activeSess) {
      return {
        points: normalizeSamples(activeSess.samples),
        subtitle: `Live active session · ${activeSess.samples.length} samples`,
        isLive: true,
      };
    }

    const rolling = normalizeSamples(liveSamples);
    if (rolling.length >= 2) {
      return {
        points: rolling,
        subtitle: `Live browser window · ${rolling.length} readings`,
        isLive: Boolean(telemetry.home_charging_active),
      };
    }

    const latestWithSamples = (sessions || []).find(
      (s) => s && Array.isArray(s.samples) && s.samples.length >= 2
    );
    if (latestWithSamples) {
      const dateStr = new Date(latestWithSamples.started_at).toLocaleDateString();
      return {
        points: normalizeSamples(latestWithSamples.samples),
        subtitle: `Latest session · ${dateStr} (${latestWithSamples.samples.length} samples)`,
        isLive: false,
      };
    }

    const now = Date.now();
    const curW = Math.round(telemetry.power_w || 0);
    const curSoc = typeof telemetry.soc_percent === 'number' ? telemetry.soc_percent : null;
    return {
      points: [
        { t: now - 60000, ts: new Date(now - 60000).toISOString(), powerW: curW, soc: curSoc },
        { t: now, ts: new Date(now).toISOString(), powerW: curW, soc: curSoc },
      ],
      subtitle: 'Standby baseline — awaiting live charging samples',
      isLive: false,
    };
  }, [sessions, liveSamples, telemetry.home_charging_active, telemetry.power_w, telemetry.soc_percent]);

  const chart = useMemo(() => {
    const pts = series.points;
    const minT = pts[0].t;
    const maxT = Math.max(pts[pts.length - 1].t, minT + 1000);
    const spanT = maxT - minT;

    const rawMaxP = pts.reduce((acc, p) => Math.max(acc, p.powerW), 0);
    const maxP = rawMaxP > 0 ? Math.max(5000, Math.ceil((rawMaxP * 1.15) / 1000) * 1000) : 5000;
    const avgP = pts.reduce((acc, p) => acc + p.powerW, 0) / Math.max(1, pts.length);

    const innerW = WIDTH - PAD.left - PAD.right;
    const innerH = HEIGHT - PAD.top - PAD.bottom;

    const xOf = (t) => PAD.left + ((t - minT) / spanT) * innerW;
    const yP = (w) => PAD.top + innerH - (Math.max(0, Math.min(maxP, w)) / maxP) * innerH;
    const yS = (s) => PAD.top + innerH - (Math.max(0, Math.min(100, s)) / 100) * innerH;

    const powerLine = pts
      .map((p, i) => `${i === 0 ? 'M' : 'L'}${xOf(p.t).toFixed(1)},${yP(p.powerW).toFixed(1)}`)
      .join(' ');
    const baseY = (PAD.top + innerH).toFixed(1);
    const powerArea = `${powerLine} L${xOf(pts[pts.length - 1].t).toFixed(1)},${baseY} L${xOf(pts[0].t).toFixed(1)},${baseY} Z`;

    const socPts = pts.filter((p) => p.soc !== null);
    const socLine = socPts
      .map((p, i) => `${i === 0 ? 'M' : 'L'}${xOf(p.t).toFixed(1)},${yS(p.soc).toFixed(1)}`)
      .join(' ');

    return {
      pts,
      minT,
      maxT,
      maxP,
      rawMaxP,
      avgP,
      innerW,
      innerH,
      xOf,
      yP,
      yS,
      powerLine,
      powerArea,
      socLine,
      hasSoc: socPts.length > 0,
      lastPt: pts[pts.length - 1],
    };
  }, [series]);

  const activePoint = hoverIdx !== null && chart.pts[hoverIdx] ? chart.pts[hoverIdx] : null;
  const activeX = activePoint ? chart.xOf(activePoint.t) : 0;
  const tooltipLeftPct = activePoint ? (activeX / WIDTH) * 100 : 0;

  const handlePointerMove = (e) => {
    const rect = e.currentTarget.getBoundingClientRect();
    if (!rect.width) return;
    const xSvg = ((e.clientX - rect.left) / rect.width) * WIDTH;
    let best = 0;
    let bestDist = Infinity;
    for (let i = 0; i < chart.pts.length; i++) {
      const dist = Math.abs(chart.xOf(chart.pts[i].t) - xSvg);
      if (dist < bestDist) {
        bestDist = dist;
        best = i;
      }
    }
    setHoverIdx(best);
  };

  const pollModeLabel = telemetry.car_poll_mode
    ? `${telemetry.car_poll_mode}${telemetry.car_poll_mode === 'idle' ? ' · 15m' : telemetry.car_poll_mode === 'charging' ? ' · 20s' : ''}`
    : providerDisplayName;

  return (
    <section className="panel card-block" aria-label="Live Power and Battery SoC Chart">
      <div className="card-head">
        <div>
          <h3 className="card-title">Power &amp; Battery SoC</h3>
          <p className="card-sub">{series.subtitle}</p>
        </div>
        <div className="legend">
          <span className="legend-item">
            <span className="legend-swatch swatch-power" />
            <span>Power (W)</span>
          </span>
          <span className="legend-item">
            <span className="legend-swatch swatch-soc" />
            <span>Battery SoC (%)</span>
          </span>
        </div>
      </div>

      <div className="chart-shell">
        <svg
          viewBox={`0 0 ${WIDTH} ${HEIGHT}`}
          className="svg-fluid"
          role="img"
          aria-label="Dual-axis charging power and battery state of charge line chart"
          onMouseMove={handlePointerMove}
          onMouseLeave={() => setHoverIdx(null)}
        >
          <defs>
            <linearGradient id="livePowerGrad" x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor="#1d7a52" stopOpacity="0.24" />
              <stop offset="100%" stopColor="#1d7a52" stopOpacity="0.01" />
            </linearGradient>
            <clipPath id="liveChartReveal">
              <rect className="chart-reveal-rect" x="0" y="0" width={WIDTH} height={HEIGHT} />
            </clipPath>
          </defs>

          {[0, 0.25, 0.5, 0.75, 1].map((frac) => {
            const y = PAD.top + chart.innerH * (1 - frac);
            const pLabel = frac === 0 ? '0W' : `${((chart.maxP * frac) / 1000).toFixed(1)}k`;
            return (
              <g key={frac}>
                <line
                  x1={PAD.left}
                  x2={WIDTH - PAD.right}
                  y1={y}
                  y2={y}
                  className="chart-grid-line"
                />
                <text x={PAD.left - 8} y={y + 4} textAnchor="end" className="chart-axis-label">
                  {pLabel}
                </text>
                <text x={WIDTH - PAD.right + 8} y={y + 4} textAnchor="start" className="chart-axis-label chart-label-soc">
                  {Math.round(frac * 100)}%
                </text>
              </g>
            );
          })}

          <g clipPath="url(#liveChartReveal)">
            <path d={chart.powerArea} fill="url(#livePowerGrad)" />
            <path d={chart.powerLine} className="chart-power-line" />
            {chart.hasSoc && <path d={chart.socLine} className="chart-soc-line" />}
          </g>

          {/* X-axis ticks */}
          <text x={PAD.left} y={HEIGHT - 7} textAnchor="start" className="chart-axis-label">
            {formatTime(chart.pts[0].ts).slice(0, 5)}
          </text>
          <text x={PAD.left + chart.innerW / 2} y={HEIGHT - 7} textAnchor="middle" className="chart-axis-label">
            {formatTime(new Date((chart.minT + chart.maxT) / 2).toISOString()).slice(0, 5)}
          </text>
          <text x={WIDTH - PAD.right} y={HEIGHT - 7} textAnchor="end" className="chart-axis-label">
            {formatTime(chart.lastPt.ts).slice(0, 5)}
          </text>

          {/* Live pulsing endpoint */}
          <circle
            cx={chart.xOf(chart.lastPt.t)}
            cy={chart.yP(chart.lastPt.powerW)}
            r="5"
            className={`live-pulse ${series.isLive ? '' : 'paused'}`}
          />
          <circle
            cx={chart.xOf(chart.lastPt.t)}
            cy={chart.yP(chart.lastPt.powerW)}
            r="4"
            className="chart-dot-power"
          />
          {chart.lastPt.soc !== null && (
            <circle
              cx={chart.xOf(chart.lastPt.t)}
              cy={chart.yS(chart.lastPt.soc)}
              r="3.5"
              className="chart-dot-soc"
            />
          )}

          {/* Hover crosshair */}
          {activePoint && (
            <g>
              <line
                x1={activeX}
                x2={activeX}
                y1={PAD.top}
                y2={PAD.top + chart.innerH}
                className="chart-crosshair"
              />
              <circle
                cx={activeX}
                cy={chart.yP(activePoint.powerW)}
                r="4.5"
                className="chart-dot-power"
              />
              {activePoint.soc !== null && (
                <circle
                  cx={activeX}
                  cy={chart.yS(activePoint.soc)}
                  r="4"
                  className="chart-dot-soc"
                />
              )}
            </g>
          )}
        </svg>

        {activePoint && (
          <div
            className="chart-tooltip"
            style={{
              left: tooltipLeftPct > 72 ? `calc(${tooltipLeftPct}% - 152px)` : `calc(${tooltipLeftPct}% + 12px)`,
            }}
          >
            <div className="chart-tooltip-time mono">{formatTime(activePoint.ts)}</div>
            <div className="chart-tooltip-row">
              <span>Power</span>
              <strong className="mono" style={{ color: 'var(--ok)' }}>
                {formatPower(activePoint.powerW)}
              </strong>
            </div>
            {activePoint.soc !== null && (
              <div className="chart-tooltip-row">
                <span>SoC</span>
                <strong className="mono" style={{ color: 'var(--accent2)' }}>
                  {activePoint.soc.toFixed(1)}%
                </strong>
              </div>
            )}
          </div>
        )}
      </div>

      <div className="chart-stats-row mono">
        <span>Current <strong>{formatPower(telemetry.power_w || 0)}</strong></span>
        <span>Avg <strong>{formatPower(chart.avgP)}</strong></span>
        <span>Peak <strong>{formatPower(chart.rawMaxP)}</strong></span>
        <span>
          Last poll <strong>{formatTime(telemetry.last_volvo_poll_at)}</strong> ({pollModeLabel})
        </span>
      </div>
    </section>
  );
}
