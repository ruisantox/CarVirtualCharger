import React from 'react';
import { formatUptime } from '../utils/formatters.js';

const PHASE_LABELS = { a: 'L1', b: 'L2', c: 'L3' };

export default function Header({
  service,
  eebus,
  oauthStatus,
  phase1,
  providerDisplayName,
  activePhases,
  pendingPeerCount,
  isEebusExpanded,
  isCarSetupExpanded,
  activeTab,
  sessionsCount,
  logsCount,
  sseConnected,
  onToggleEebus,
  onToggleCarSetup,
  onSwitchTab,
}) {
  const phaseStr = (
    Array.isArray(activePhases) && activePhases.length > 0 ? activePhases : ['a', 'b', 'c']
  )
    .map((p) => PHASE_LABELS[p] || p)
    .join('+');

  const eebusConnected = eebus?.pairing_state === 'connected';
  const eebusDotClass = eebusConnected
    ? 'dot-ok'
    : pendingPeerCount > 0 || phase1?.status === 'degraded'
      ? 'dot-warn'
      : 'dot-accent2';

  const eebusLabel = eebusConnected
    ? `Victron GX · ${phaseStr}`
    : pendingPeerCount > 0
      ? `EEBUS · ${pendingPeerCount} pending`
      : `EEBUS · ${phaseStr}`;

  const carConfigured = Boolean(oauthStatus?.configured);
  const carDotClass = carConfigured ? 'dot-ok' : 'dot-accent2';
  const carLabel = `${providerDisplayName} · ${carConfigured ? 'Connected' : 'Setup'}`;

  return (
    <>
      <header className="top-header">
        <div className="brand-block">
          <img
            src="./logo.png"
            alt="PowerFlowCharger logo"
            className="brand-logo"
          />
          <div>
            <h1>PowerFlowCharger</h1>
            <p className="brand-subtitle">
              EEBUS Virtual EVSE Bridge · Nordic Daylight
            </p>
          </div>
        </div>

        <div className="header-meta">
          <span className="uptime-readout" id="service-uptime">
            Uptime {formatUptime(service.uptime_seconds)}
          </span>
          <button
            type="button"
            id="header-eebus-pill"
            className={`conn-pill ${isEebusExpanded ? 'open' : ''}`}
            aria-expanded={isEebusExpanded}
            onClick={onToggleEebus}
            title={phase1?.detail || 'EEBUS connection & pairing settings'}
          >
            <span className={`pill-dot ${eebusDotClass}`} />
            <span>{eebusLabel}</span>
          </button>
          <button
            type="button"
            id="header-car-pill"
            className={`conn-pill ${isCarSetupExpanded ? 'open' : ''}`}
            aria-expanded={isCarSetupExpanded}
            onClick={onToggleCarSetup}
            title={`${providerDisplayName} account setup`}
          >
            <span className={`pill-dot ${carDotClass}`} />
            <span>{carLabel}</span>
          </button>
        </div>
      </header>

      <nav className="nav-tabs" aria-label="Primary navigation">
        <button
          type="button"
          id="tab-dashboard"
          className={`nav-tab ${activeTab === 'dashboard' ? 'active' : ''}`}
          aria-current={activeTab === 'dashboard' ? 'page' : undefined}
          onClick={() => onSwitchTab('dashboard')}
        >
          Overview
        </button>
        <button
          type="button"
          id="tab-sessions"
          className={`nav-tab ${activeTab === 'sessions' ? 'active' : ''}`}
          aria-current={activeTab === 'sessions' ? 'page' : undefined}
          onClick={() => onSwitchTab('sessions')}
        >
          Sessions
          {sessionsCount > 0 && <span className="nav-tab-count">{sessionsCount}</span>}
        </button>
        <button
          type="button"
          id="tab-logs"
          className={`nav-tab ${activeTab === 'logs' ? 'active' : ''}`}
          aria-current={activeTab === 'logs' ? 'page' : undefined}
          onClick={() => onSwitchTab('logs')}
        >
          <span className={`nav-sse-dot ${sseConnected ? 'live' : ''}`} aria-hidden="true" />
          Logs
          {logsCount > 0 && <span className="nav-tab-count">{logsCount}</span>}
        </button>
        <button
          type="button"
          id="tab-guide"
          className={`nav-tab ${activeTab === 'guide' ? 'active' : ''}`}
          aria-current={activeTab === 'guide' ? 'page' : undefined}
          onClick={() => onSwitchTab('guide')}
        >
          Guide
        </button>
      </nav>
    </>
  );
}
