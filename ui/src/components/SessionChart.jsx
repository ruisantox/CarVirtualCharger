import React, { useMemo, useState } from 'react';
import { formatPower, formatTime } from '../utils/formatters.js';

const WIDTH = 560;
const HEIGHT = 180;
const PAD = { top: 18, right: 44, bottom: 26, left: 52 };

function buildFallbackSamples(session) {
  if (!session?.started_at) return [];
  const startTs = new Date(session.started_at).getTime();
  if (Number.isNaN(startTs)) return [];
  const endTs = session.ended_at
    ? new Date(session.ended_at).getTime()
    : startTs + (session.duration_seconds || 0) * 1000;
  const pts = [
    {
      ts: new Date(startTs).toISOString(),
      power_w: session.avg_power_w || 0,
      soc_percent: typeof session.start_soc_percent === 'number' ? session.start_soc_percent : undefined,
    },
  ];
  if (endTs > startTs) {
    pts.push({
      ts: new Date(endTs).toISOString(),
      power_w: session.avg_power_w || 0,
      soc_percent: typeof session.end_soc_percent === 'number' ? session.end_soc_percent : undefined,
    });
  }
  return pts;
}

export default function SessionChart({ session }) {
  const [hoverIdx, setHoverIdx] = useState(null);

  const chart = useMemo(() => {
    const raw =
      Array.isArray(session?.samples) && session.samples.length >= 2
        ? session.samples
        : buildFallbackSamples(session);

    const isFallback = !(Array.isArray(session?.samples) && session.samples.length >= 2);
    const points = raw
      .map((s) => ({
        t: new Date(s.ts).getTime(),
        ts: s.ts,
        powerW: typeof s.power_w === 'number' ? s.power_w : 0,
        soc: typeof s.soc_percent === 'number' ? s.soc_percent : null,
      }))
      .filter((p) => !Number.isNaN(p.t))
      .sort((a, b) => a.t - b.t);

    if (points.length < 2) {
      return { points, isFallback, ready: false };
    }

    const minT = points[0].t;
    const maxT = Math.max(points[points.length - 1].t, minT + 1000);
    const spanT = maxT - minT;

    const rawMaxP = points.reduce((acc, p) => Math.max(acc, p.powerW), 0);
    const maxP = rawMaxP > 0 ? Math.ceil((rawMaxP * 1.15) / 500) * 500 : 1000;

    const innerW = WIDTH - PAD.left - PAD.right;
    const innerH = HEIGHT - PAD.top - PAD.bottom;

    const xOf = (t) => PAD.left + ((t - minT) / spanT) * innerW;
    const yPowerOf = (p) => PAD.top + innerH - (Math.max(0, p) / maxP) * innerH;
    const ySocOf = (soc) => PAD.top + innerH - (Math.max(0, Math.min(100, soc)) / 100) * innerH;

    const powerLine = points
      .map((p, i) => `${i === 0 ? 'M' : 'L'}${xOf(p.t).toFixed(1)},${yPowerOf(p.powerW).toFixed(1)}`)
      .join(' ');
    const baseY = (PAD.top + innerH).toFixed(1);
    const powerArea = `${powerLine} L${xOf(points[points.length - 1].t).toFixed(1)},${baseY} L${xOf(points[0].t).toFixed(1)},${baseY} Z`;

    const socPoints = points.filter((p) => p.soc !== null);
    const socLine = socPoints
      .map((p, i) => `${i === 0 ? 'M' : 'L'}${xOf(p.t).toFixed(1)},${ySocOf(p.soc).toFixed(1)}`)
      .join(' ');

    return {
      points,
      isFallback,
      ready: true,
      minT,
      maxT,
      maxP,
      innerW,
      innerH,
      xOf,
      yPowerOf,
      ySocOf,
      powerLine,
      powerArea,
      socLine,
      hasSoc: socPoints.length > 0,
      hasPower: rawMaxP > 0,
    };
  }, [session]);

  if (!chart.ready) {
    return (
      <div className="session-chart-empty">
        Not enough samples recorded yet to plot power and battery SoC.
      </div>
    );
  }

  const activePoint =
    hoverIdx !== null && chart.points[hoverIdx] ? chart.points[hoverIdx] : null;

  const handleMouseMove = (e) => {
    const rect = e.currentTarget.getBoundingClientRect();
    if (!rect.width) return;
    const xSvg = ((e.clientX - rect.left) / rect.width) * WIDTH;
    let best = 0;
    let bestDist = Infinity;
    for (let i = 0; i < chart.points.length; i++) {
      const dist = Math.abs(chart.xOf(chart.points[i].t) - xSvg);
      if (dist < bestDist) {
        bestDist = dist;
        best = i;
      }
    }
    setHoverIdx(best);
  };

  return (
    <div className="session-chart-wrap">
      <div className="session-chart-header">
        <div className="session-chart-legend">
          <span className="legend-item">
            <span className="legend-swatch swatch-power" />
            <span>Power (W)</span>
          </span>
          <span className="legend-item">
            <span className="legend-swatch swatch-soc" />
            <span>Battery SoC (%)</span>
          </span>
        </div>
        <div className="session-chart-readout mono">
          {activePoint ? (
            <>
              <span>{formatTime(activePoint.ts)}</span>
              <span>· {formatPower(activePoint.powerW)}</span>
              {activePoint.soc !== null && <span>· {activePoint.soc.toFixed(1)}%</span>}
            </>
          ) : chart.isFallback ? (
            <span>Summary trend (start → end)</span>
          ) : (
            <span>{chart.points.length} samples</span>
          )}
        </div>
      </div>

      <svg
        viewBox={`0 0 ${WIDTH} ${HEIGHT}`}
        className="session-chart-svg"
        role="img"
        aria-label="Charging power and battery state of charge over time"
        onMouseMove={handleMouseMove}
        onMouseLeave={() => setHoverIdx(null)}
      >
        <defs>
          <linearGradient id="sessionPowerGrad" x1="0" y1="0" x2="0" y2="1">
            <stop offset="0%" stopColor="#1d7a52" stopOpacity="0.24" />
            <stop offset="100%" stopColor="#1d7a52" stopOpacity="0.01" />
          </linearGradient>
        </defs>

        {/* Horizontal gridlines */}
        {[0, 0.5, 1].map((frac) => {
          const y = PAD.top + chart.innerH * (1 - frac);
          const pLabel = frac === 0 ? '0' : `${(chart.maxP * frac / 1000).toFixed(1)}kW`;
          const sLabel = `${Math.round(frac * 100)}%`;
          return (
            <g key={frac}>
              <line
                x1={PAD.left}
                x2={WIDTH - PAD.right}
                y1={y}
                y2={y}
                className="chart-grid-line"
              />
              <text x={PAD.left - 6} y={y + 4} textAnchor="end" className="chart-axis-label chart-label-power">
                {pLabel}
              </text>
              <text x={WIDTH - PAD.right + 6} y={y + 4} textAnchor="start" className="chart-axis-label chart-label-soc">
                {sLabel}
              </text>
            </g>
          );
        })}

        {/* Power area + line */}
        {chart.hasPower && <path d={chart.powerArea} fill="url(#sessionPowerGrad)" />}
        <path d={chart.powerLine} className="chart-power-line" />

        {/* SoC line */}
        {chart.hasSoc && <path d={chart.socLine} className="chart-soc-line" />}

        {/* X-axis start/mid/end time labels */}
        <text x={PAD.left} y={HEIGHT - 6} textAnchor="start" className="chart-axis-label">
          {formatTime(chart.points[0].ts)}
        </text>
        <text x={PAD.left + chart.innerW / 2} y={HEIGHT - 6} textAnchor="middle" className="chart-axis-label">
          {formatTime(new Date((chart.minT + chart.maxT) / 2).toISOString())}
        </text>
        <text x={WIDTH - PAD.right} y={HEIGHT - 6} textAnchor="end" className="chart-axis-label">
          {formatTime(chart.points[chart.points.length - 1].ts)}
        </text>

        {/* Hover crosshair */}
        {activePoint && (
          <g>
            <line
              x1={chart.xOf(activePoint.t)}
              x2={chart.xOf(activePoint.t)}
              y1={PAD.top}
              y2={PAD.top + chart.innerH}
              className="chart-crosshair"
            />
            <circle
              cx={chart.xOf(activePoint.t)}
              cy={chart.yPowerOf(activePoint.powerW)}
              r="3.5"
              className="chart-dot-power"
            />
            {activePoint.soc !== null && (
              <circle
                cx={chart.xOf(activePoint.t)}
                cy={chart.ySocOf(activePoint.soc)}
                r="3.5"
                className="chart-dot-soc"
              />
            )}
          </g>
        )}
      </svg>
    </div>
  );
}
