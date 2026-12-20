import React from 'react';
import { formatUptime, phaseChipClass } from '../utils/formatters.js';

export default function Header({
  service,
  phase1,
  phase2,
  providerDisplayName,
  activeTab,
  sessionsCount,
  onSwitchTab,
}) {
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
              EEBUS Virtual EVSE Bridge for EEBUS EMS
            </p>
          </div>
        </div>

        <div className="header-meta">
          <div className="uptime-readout" id="service-uptime">
            Uptime {formatUptime(service.uptime_seconds)}
          </div>
          <div className={`phase-chip ${phaseChipClass(phase1)}`} title={phase1?.detail || ''}>
            <span className="dot" />
            <span>EEBUS: {phase1?.status || 'starting'}</span>
          </div>
          <div className={`phase-chip ${phaseChipClass(phase2)}`} title={phase2?.detail || ''}>
            <span className="dot" />
            <span>Car {providerDisplayName}: {phase2?.status || 'disabled'}</span>
          </div>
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
          Dashboard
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
          id="tab-guide"
          className={`nav-tab ${activeTab === 'guide' ? 'active' : ''}`}
          aria-current={activeTab === 'guide' ? 'page' : undefined}
          onClick={() => onSwitchTab('guide')}
        >
          How It Works &amp; Pairing Guide
        </button>
      </nav>
    </>
  );
}
