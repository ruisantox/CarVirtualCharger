import React, { useEffect, useMemo, useRef, useState } from 'react';

const MAX_LOG_BUFFER = 200;

function formatUptime(seconds) {
  if (typeof seconds !== 'number' || seconds < 0) return '0s';
  const d = Math.floor(seconds / 86400);
  const h = Math.floor((seconds % 86400) / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  const s = Math.floor(seconds % 60);
  if (d > 0) return `${d}d ${h}h ${m}m`;
  if (h > 0) return `${h}h ${m}m ${s}s`;
  if (m > 0) return `${m}m ${s}s`;
  return `${s}s`;
}

function formatTime(isoString) {
  if (!isoString) return 'Never';
  const d = new Date(isoString);
  if (Number.isNaN(d.getTime())) return isoString;
  return d.toLocaleTimeString([], { hour12: false, hour: '2-digit', minute: '2-digit', second: '2-digit' });
}

function copyTextFallback(text) {
  const textarea = document.createElement('textarea');
  textarea.value = text;
  textarea.setAttribute('readonly', '');
  textarea.style.position = 'fixed';
  textarea.style.top = '-9999px';
  document.body.appendChild(textarea);
  textarea.select();
  let ok = false;
  try {
    ok = document.execCommand('copy');
  } catch {
    ok = false;
  }
  document.body.removeChild(textarea);
  return ok;
}

function phaseChipClass(mod) {
  if (!mod || !mod.enabled) return 'status-disabled';
  if (mod.status === 'running') return 'status-running';
  if (mod.status === 'error') return 'status-error';
  if (mod.status === 'unconfigured' || mod.status === 'degraded') return 'status-unconfigured';
  return 'status-disabled';
}

function pairingBadgeClass(state) {
  if (state === 'connected') return 'badge-ok';
  if (state === 'paired_disconnected') return 'badge-info';
  return 'badge-warn';
}

export default function App() {
  const [status, setStatus] = useState(null);
  const [statusError, setStatusError] = useState('');
  const [copied, setCopied] = useState(false);

  const [logs, setLogs] = useState([]);
  const [sseConnected, setSseConnected] = useState(false);
  const [autoScroll, setAutoScroll] = useState(true);
  const [levelFilter, setLevelFilter] = useState('ALL');
  const [moduleFilter, setModuleFilter] = useState('ALL');
  const [searchQuery, setSearchQuery] = useState('');

  const logContainerRef = useRef(null);
  const seenIdsRef = useRef(new Set());

  useEffect(() => {
    let active = true;
    const fetchStatus = async () => {
      try {
        const res = await fetch('./api/status', { cache: 'no-store' });
        if (!res.ok) {
          throw new Error(`HTTP ${res.status}`);
        }
        const data = await res.json();
        if (active) {
          setStatus(data);
          setStatusError('');
        }
      } catch (err) {
        if (active) {
          setStatusError(err instanceof Error ? err.message : 'Unable to reach backend API');
        }
      }
    };

    fetchStatus();
    const timer = setInterval(fetchStatus, 2000);
    return () => {
      active = false;
      clearInterval(timer);
    };
  }, []);

  useEffect(() => {
    let active = true;
    let source = null;

    const appendEntries = (entries) => {
      if (!active || !Array.isArray(entries) || entries.length === 0) return;
      setLogs((prev) => {
        const next = [...prev];
        let changed = false;
        for (const entry of entries) {
          if (!entry || seenIdsRef.current.has(entry.id)) continue;
          seenIdsRef.current.add(entry.id);
          next.push(entry);
          changed = true;
        }
        if (!changed) return prev;
        if (next.length > MAX_LOG_BUFFER) {
          const trimmed = next.slice(next.length - MAX_LOG_BUFFER);
          seenIdsRef.current = new Set(trimmed.map((item) => item.id));
          return trimmed;
        }
        return next;
      });
    };

    // Initial snapshot fallback
    fetch('./api/logs?limit=200', { cache: 'no-store' })
      .then((r) => (r.ok ? r.json() : []))
      .then((data) => appendEntries(data))
      .catch(() => {});

    const connectSSE = () => {
      if (!active) return;
      source = new EventSource('./api/logs/stream');
      source.onopen = () => {
        if (active) setSseConnected(true);
      };
      source.addEventListener('log', (evt) => {
        try {
          const entry = JSON.parse(evt.data);
          appendEntries([entry]);
        } catch {
          // ignore malformed SSE payloads
        }
      });
      source.onerror = () => {
        if (active) setSseConnected(false);
      };
    };

    connectSSE();
    return () => {
      active = false;
      if (source) source.close();
    };
  }, []);

  const filteredLogs = useMemo(() => {
    const q = searchQuery.trim().toLowerCase();
    return logs.filter((entry) => {
      if (levelFilter !== 'ALL' && entry.level !== levelFilter) return false;
      if (moduleFilter !== 'ALL' && entry.module !== moduleFilter) return false;
      if (q && !entry.message.toLowerCase().includes(q) && !entry.module.toLowerCase().includes(q)) {
        return false;
      }
      return true;
    });
  }, [logs, levelFilter, moduleFilter, searchQuery]);

  useEffect(() => {
    if (!autoScroll || !logContainerRef.current) return;
    logContainerRef.current.scrollTop = logContainerRef.current.scrollHeight;
  }, [filteredLogs, autoScroll]);

  const handleCopySKI = async () => {
    const rawSki = status?.eebus?.ski || '';
    if (!rawSki) return;
    let ok = false;
    if (navigator.clipboard && window.isSecureContext) {
      try {
        await navigator.clipboard.writeText(rawSki);
        ok = true;
      } catch {
        ok = false;
      }
    }
    if (!ok) {
      ok = copyTextFallback(rawSki);
    }
    if (ok) {
      setCopied(true);
      setTimeout(() => setCopied(false), 1800);
    }
  };

  const handleClearLogs = () => {
    setLogs([]);
  };

  const eebus = status?.eebus || {};
  const telemetry = status?.telemetry || {};
  const modules = status?.modules || {};
  const service = status?.service || {};

  const phase1 = modules.phase1_eebus;
  const phase2 = modules.phase2_volvo;
  const phase3 = modules.phase3_shelly;

  const totalEnergyKWh = ((telemetry.total_energy_wh || 0) / 1000).toFixed(2);
  const sessionEnergyKWh = ((telemetry.session_energy_wh || 0) / 1000).toFixed(2);
  const powerW = Math.round(telemetry.power_w || 0);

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
    <div className="app-shell">
      <header className="top-header">
        <div className="brand-block">
          <h1>CarVirtualCharger</h1>
          <p className="brand-subtitle">
            EEBUS Virtual EVSE Bridge for Victron GX (Venus OS v3.80+)
          </p>
        </div>

        <div className="header-meta">
          <div className="uptime-readout" id="service-uptime">
            Uptime {formatUptime(service.uptime_seconds)}
          </div>
          <div className={`phase-chip ${phaseChipClass(phase1)}`} title={phase1?.detail || ''}>
            <span className="dot" />
            <span>P1 EEBUS: {phase1?.status || 'starting'}</span>
          </div>
          <div className={`phase-chip ${phaseChipClass(phase2)}`} title={phase2?.detail || ''}>
            <span className="dot" />
            <span>P2 Volvo: {phase2?.status || 'disabled'}</span>
          </div>
          <div className={`phase-chip ${phaseChipClass(phase3)}`} title={phase3?.detail || ''}>
            <span className="dot" />
            <span>P3 Shelly: {phase3?.status || 'disabled'}</span>
          </div>
        </div>
      </header>

      {statusError && (
        <div className="banner-error" role="alert" id="api-error-banner">
          <span>API connection issue ({statusError}). Retrying every 2s...</span>
        </div>
      )}

      <section className="panel pairing-card" aria-label="EEBUS Pairing">
        <div className="pairing-top">
          <div>
            <div className="section-label">Phase 1 · EEBUS SHIP / SPINE Endpoint</div>
            <div className="pairing-title-row">
              <h2 className="pairing-title">Victron GX Pairing &amp; SKI</h2>
              <span
                id="victron-pairing-badge"
                className={`status-badge ${pairingBadgeClass(eebus.pairing_state)}`}
              >
                <span className="dot" />
                <span>{eebus.pairing_label || 'Waiting for Pairing'}</span>
              </span>
            </div>

            <div className="ski-row">
              <code className="ski-box" id="eebus-ski-value">
                {eebus.ski_formatted || eebus.ski || 'Initializing certificate...'}
              </code>
              <button
                type="button"
                id="copy-ski-button"
                className={`btn ${copied ? 'btn-copied' : ''}`}
                onClick={handleCopySKI}
                disabled={!eebus.ski}
              >
                {copied ? 'Copied SKI' : 'Copy SKI'}
              </button>
            </div>
          </div>

          <div className="meta-item">
            <span>SHIP ID:</span>
            <strong className="mono">{eebus.ship_id || '—'}</strong>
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
      </section>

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
            {telemetry.phase_powers_w && (
              <div className="phase-breakdown">
                <span>L1 {Math.round(telemetry.phase_powers_w.a || 0)}W</span>
                <span>L2 {Math.round(telemetry.phase_powers_w.b || 0)}W</span>
                <span>L3 {Math.round(telemetry.phase_powers_w.c || 0)}W</span>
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
            <span>Shelly poll: {formatTime(telemetry.last_shelly_poll_at)}</span>
            {telemetry.last_shelly_error && (
              <span className="poll-error">{telemetry.last_shelly_error}</span>
            )}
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
              Volvo state: {telemetry.charger_connection_status || 'N/A'} /{' '}
              {telemetry.charging_status || 'N/A'}
            </span>
            <span>Volvo poll: {formatTime(telemetry.last_volvo_poll_at)}</span>
            {telemetry.last_volvo_error && (
              <span className="poll-error">{telemetry.last_volvo_error}</span>
            )}
          </div>
        </article>

        <article className="panel metric-card">
          <div className="metric-header">
            <span className="metric-title">Volvo Battery SoC</span>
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
                  ? 'Awaiting Volvo state'
                  : 'Volvo module disabled'}
            </span>
          </div>
        </article>
      </section>

      <section className="panel log-panel" aria-label="Live Log Console">
        <div className="log-toolbar">
          <div className="log-toolbar-left">
            <span className="log-toolbar-title">Live Log Console</span>
            <span className={`status-badge ${sseConnected ? 'badge-ok' : 'badge-warn'}`}>
              <span className="dot" />
              <span>{sseConnected ? 'SSE Live' : 'Reconnecting'}</span>
            </span>
          </div>

          <div className="log-controls">
            <select
              id="log-level-filter"
              className="select-input"
              aria-label="Filter logs by level"
              value={levelFilter}
              onChange={(e) => setLevelFilter(e.target.value)}
            >
              <option value="ALL">All Levels</option>
              <option value="DEBUG">DEBUG</option>
              <option value="INFO">INFO</option>
              <option value="WARN">WARN</option>
              <option value="ERROR">ERROR</option>
            </select>

            <select
              id="log-module-filter"
              className="select-input"
              aria-label="Filter logs by module"
              value={moduleFilter}
              onChange={(e) => setModuleFilter(e.target.value)}
            >
              <option value="ALL">All Modules</option>
              <option value="core">core</option>
              <option value="eebus">eebus</option>
              <option value="volvo">volvo</option>
              <option value="shelly">shelly</option>
              <option value="web">web</option>
            </select>

            <input
              id="log-search-input"
              type="search"
              className="text-input"
              placeholder="Search logs..."
              aria-label="Search log messages"
              value={searchQuery}
              onChange={(e) => setSearchQuery(e.target.value)}
            />

            <button
              type="button"
              id="log-autoscroll-toggle"
              className="btn btn-sm"
              onClick={() => setAutoScroll((prev) => !prev)}
            >
              {autoScroll ? 'Pause Scroll' : 'Resume Scroll'}
            </button>

            <button
              type="button"
              id="log-clear-button"
              className="btn btn-sm"
              onClick={handleClearLogs}
            >
              Clear View
            </button>
          </div>
        </div>

        <div className="log-stream" ref={logContainerRef} id="log-terminal-body">
          {filteredLogs.length === 0 ? (
            <div className="log-empty">No matching log lines yet.</div>
          ) : (
            filteredLogs.map((entry) => (
              <div className="log-line" key={entry.id}>
                <span className="log-ts">{formatTime(entry.timestamp)}</span>
                <span className={`log-lvl lvl-${entry.level}`}>{entry.level}</span>
                <span className="log-mod">[{entry.module}]</span>
                <span className="log-msg">{entry.message}</span>
              </div>
            ))
          )}
        </div>
      </section>
    </div>
  );
}
