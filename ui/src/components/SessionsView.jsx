import React from 'react';
import SessionChart from './SessionChart.jsx';
import { HomeAwayDonut, MonthlyEnergyChart } from './EnergyCharts.jsx';
import {
  MONTH_NAMES,
  formatDuration,
  formatPower,
  formatTime,
  isHomeSession,
} from '../utils/formatters.js';

export function RecentSessionsPanel({ sessions, onViewAll, onSelectSession }) {
  return (
    <section className="panel sessions-panel" aria-label="Charging Sessions">
      <div className="log-toolbar">
        <div className="log-toolbar-left">
          <span className="log-toolbar-title">Recent Charging Sessions</span>
          <span className="status-badge badge-muted">
            <span className="dot" />
            <span>{sessions.length} stored</span>
          </span>
        </div>
        <button
          type="button"
          id="view-all-sessions-button"
          className="btn btn-sm"
          onClick={onViewAll}
        >
          View All Sessions →
        </button>
      </div>
      {sessions.length === 0 ? (
        <div className="sessions-empty">
          No charging sessions recorded yet. Home and away charging sessions are saved
          automatically to <code>/data/sessions.json</code>.
        </div>
      ) : (
        <div className="sessions-table-wrap">
          <table className="data-table sessions-table">
            <thead>
              <tr>
                <th>Started</th>
                <th>Location</th>
                <th className="num">Energy</th>
                <th className="num">Duration</th>
                <th className="num">SoC</th>
                <th className="num">Avg / Peak</th>
              </tr>
            </thead>
            <tbody>
              {sessions.slice(0, 5).map((sess) => {
                const home = isHomeSession(sess);
                return (
                  <tr
                    key={sess.id}
                    className="session-row"
                    onClick={() => onSelectSession(sess)}
                  >
                    <td className="mono">{new Date(sess.started_at).toLocaleString()}</td>
                    <td>
                      <span className={`status-badge ${home ? 'badge-ok' : 'badge-warn'}`}>
                        <span className="dot" />
                        <span>
                          {home ? 'Home' : 'Away'}
                          {sess.active ? ' · Live' : ''}
                        </span>
                      </span>
                    </td>
                    <td className="mono num">
                      {((sess.energy_wh || 0) / 1000).toFixed(2)} kWh
                    </td>
                    <td className="mono num">{formatDuration(sess.duration_seconds)}</td>
                    <td className="mono num">
                      {typeof sess.start_soc_percent === 'number'
                        ? `${Math.round(sess.start_soc_percent)}% → ${
                            typeof sess.end_soc_percent === 'number'
                              ? `${Math.round(sess.end_soc_percent)}%`
                              : '—'
                          }`
                        : '—'}
                    </td>
                    <td className="mono num">
                      {formatPower(sess.avg_power_w || 0)} /{' '}
                      {formatPower(sess.peak_power_w || 0)}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}

export function SessionsPage({
  sessionLocFilter,
  sessionYearFilter,
  sessionMonthFilter,
  sessionYears,
  sessionSummary,
  groupedSessions,
  csvExportUrl,
  onLocFilterChange,
  onYearFilterChange,
  onMonthFilterChange,
  onSelectSession,
}) {
  return (
    <main id="sessions-page" className="guide-stack" aria-label="Charging Sessions History">
      <section className="panel sessions-toolbar-card">
        <div className="sessions-toolbar-top">
          <div>
            <div className="section-label">Charging History · /data/sessions.json</div>
            <h2 className="sessions-page-title">Charging Sessions</h2>
          </div>
          <a
            id="export-sessions-csv"
            className="btn btn-sm"
            href={csvExportUrl}
            download="charging-sessions.csv"
          >
            Export CSV
          </a>
        </div>

        <div className="sessions-filters">
          <div className="segmented-control" role="group" aria-label="Filter by location">
            <button
              type="button"
              id="sessions-filter-all"
              className={`seg-btn ${sessionLocFilter === 'all' ? 'active' : ''}`}
              onClick={() => onLocFilterChange('all')}
            >
              All
            </button>
            <button
              type="button"
              id="sessions-filter-home"
              className={`seg-btn ${sessionLocFilter === 'home' ? 'active' : ''}`}
              onClick={() => onLocFilterChange('home')}
            >
              Home
            </button>
            <button
              type="button"
              id="sessions-filter-away"
              className={`seg-btn ${sessionLocFilter === 'away' ? 'active' : ''}`}
              onClick={() => onLocFilterChange('away')}
            >
              Away / Public
            </button>
          </div>

          <select
            id="sessions-year-filter"
            className="select-input"
            aria-label="Filter sessions by year"
            value={sessionYearFilter}
            onChange={(e) => onYearFilterChange(e.target.value)}
          >
            <option value="ALL">All Years</option>
            {sessionYears.map((yr) => (
              <option key={yr} value={String(yr)}>
                {yr}
              </option>
            ))}
          </select>

          <select
            id="sessions-month-filter"
            className="select-input"
            aria-label="Filter sessions by month"
            value={sessionMonthFilter}
            onChange={(e) => onMonthFilterChange(e.target.value)}
          >
            <option value="ALL">All Months</option>
            {MONTH_NAMES.map((name, idx) => (
              <option key={name} value={String(idx + 1)}>
                {name}
              </option>
            ))}
          </select>
        </div>
      </section>

      <section className="sessions-summary-grid" aria-label="Session Totals">
        <article className="panel metric-card">
          <div className="metric-header">
            <span className="metric-title">Charged Energy</span>
          </div>
          <div className="metric-value">
            {sessionSummary.totalKWh.toFixed(1)}
            <span className="metric-unit">kWh</span>
          </div>
          <div className="metric-sub">
            <span>
              Home {sessionSummary.homeKWh.toFixed(1)} kWh · Away{' '}
              {sessionSummary.awayKWh.toFixed(1)} kWh
            </span>
          </div>
        </article>

        <article className="panel metric-card">
          <div className="metric-header">
            <span className="metric-title">Sessions</span>
          </div>
          <div className="metric-value">{sessionSummary.count}</div>
          <div className="metric-sub">
            <span>
              Home {sessionSummary.homeCount} · Away {sessionSummary.awayCount}
            </span>
          </div>
        </article>

        <article className="panel metric-card">
          <div className="metric-header">
            <span className="metric-title">Duration</span>
          </div>
          <div className="metric-value value-sm">
            {formatDuration(sessionSummary.totalDurationSec)}
          </div>
          <div className="metric-sub">
            <span>Effective charging time</span>
          </div>
        </article>

        <article className="panel metric-card">
          <div className="metric-header">
            <span className="metric-title">⌀ Power</span>
          </div>
          <div className="metric-value value-sm">
            {formatPower(sessionSummary.avgPowerW)}
          </div>
          <div className="metric-sub">
            <span>Weighted average</span>
          </div>
        </article>

        <article className="panel metric-card">
          <div className="metric-header">
            <span className="metric-title">Home Share</span>
            <span className="status-badge badge-ok">
              <span className="dot" />
              <span>{sessionSummary.homeSharePct}%</span>
            </span>
          </div>
          <div className="metric-value">
            {sessionSummary.homeSharePct}
            <span className="metric-unit">%</span>
          </div>
          <div className="metric-sub">
            <div className="soc-bar-track" aria-hidden="true">
              <div
                className="soc-bar-fill"
                style={{ width: `${sessionSummary.homeSharePct}%` }}
              />
            </div>
          </div>
        </article>
      </section>

      <section className="sessions-analytics-grid" aria-label="Charging Analytics">
        <MonthlyEnergyChart
          groupedSessions={groupedSessions}
          sessionLocFilter={sessionLocFilter}
        />
        <HomeAwayDonut sessionSummary={sessionSummary} />
      </section>

      {groupedSessions.length === 0 ? (
        <section className="panel sessions-empty-card">
          <p>
            No matching charging sessions found. Both <strong>Home</strong> and{' '}
            <strong>Away / Public</strong> charging sessions are recorded automatically in{' '}
            <code>/data/sessions.json</code>.
          </p>
        </section>
      ) : (
        groupedSessions.map((group) => (
          <section key={group.key} className="panel sessions-month-card">
            <div className="log-toolbar">
              <div className="log-toolbar-left">
                <span className="log-toolbar-title">{group.label}</span>
                <span className="status-badge badge-muted">
                  <span className="dot" />
                  <span>{group.items.length} sessions</span>
                </span>
              </div>
              <div className="sessions-month-subtotal mono">
                <strong>{(group.totalWh / 1000).toFixed(2)} kWh</strong>
                <span className="muted-sep">
                  (Home {(group.homeWh / 1000).toFixed(1)} · Away{' '}
                  {(group.awayWh / 1000).toFixed(1)})
                </span>
              </div>
            </div>
            <div className="sessions-table-wrap">
              <table className="data-table sessions-table">
                <thead>
                  <tr>
                    <th>Started</th>
                    <th>Location</th>
                    <th>Vehicle</th>
                    <th>Type</th>
                    <th className="num">Energy</th>
                    <th className="num">Duration</th>
                    <th className="num">SoC</th>
                    <th className="num">⌀ / Peak</th>
                  </tr>
                </thead>
                <tbody>
                  {group.items.map((sess) => {
                    const home = isHomeSession(sess);
                    return (
                      <tr
                        key={sess.id}
                        className="session-row"
                        onClick={() => onSelectSession(sess)}
                      >
                        <td className="mono">{new Date(sess.started_at).toLocaleString()}</td>
                        <td>
                          <span className={`status-badge ${home ? 'badge-ok' : 'badge-warn'}`}>
                            <span className="dot" />
                            <span>
                              {home ? 'Home' : 'Away'}
                              {sess.active ? ' · Live' : ''}
                            </span>
                          </span>
                        </td>
                        <td className="mono">{sess.vehicle || 'Car'}</td>
                        <td className="mono">{sess.charging_type || '—'}</td>
                        <td className="mono num">
                          {((sess.energy_wh || 0) / 1000).toFixed(2)} kWh
                        </td>
                        <td className="mono num">{formatDuration(sess.duration_seconds)}</td>
                        <td className="mono num">
                          {typeof sess.start_soc_percent === 'number'
                            ? `${Math.round(sess.start_soc_percent)}% → ${
                                typeof sess.end_soc_percent === 'number'
                                  ? `${Math.round(sess.end_soc_percent)}%`
                                  : '—'
                              }`
                            : '—'}
                        </td>
                        <td className="mono num">
                          {formatPower(sess.avg_power_w || 0)} /{' '}
                          {formatPower(sess.peak_power_w || 0)}
                        </td>
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </div>
          </section>
        ))
      )}
    </main>
  );
}

export function SessionDetailModal({
  selectedSession,
  sessionActionError,
  sessionDeleteBusy,
  onDeleteSession,
  onClose,
}) {
  if (!selectedSession) return null;
  return (
    <div
      className="modal-backdrop"
      role="dialog"
      aria-modal="true"
      aria-label="Charging Session Details"
      onClick={onClose}
    >
      <div className="panel modal-card" onClick={(e) => e.stopPropagation()}>
        <div className="modal-header">
          <div>
            <div className="section-label">Charging Session Details</div>
            <h3 className="modal-title">
              {new Date(selectedSession.started_at).toLocaleString()}
            </h3>
          </div>
          <span
            className={`status-badge ${
              isHomeSession(selectedSession) ? 'badge-ok' : 'badge-warn'
            }`}
          >
            <span className="dot" />
            <span>
              {isHomeSession(selectedSession) ? 'Home' : 'Away / Public'}
              {selectedSession.active ? ' · Live' : ''}
            </span>
          </span>
        </div>

        {sessionActionError && (
          <div className="banner-error" role="alert">
            <span>{sessionActionError}</span>
          </div>
        )}

        <SessionChart session={selectedSession} />

        <div className="modal-detail-grid">
          <div className="identity-tile">
            <span className="identity-tile-label">Charged Energy</span>
            <strong className="mono">
              {((selectedSession.energy_wh || 0) / 1000).toFixed(3)} kWh
            </strong>
          </div>
          <div className="identity-tile">
            <span className="identity-tile-label">Duration</span>
            <strong className="mono">{formatDuration(selectedSession.duration_seconds)}</strong>
          </div>
          <div className="identity-tile">
            <span className="identity-tile-label">⌀ Power / Peak</span>
            <strong className="mono">
              {formatPower(selectedSession.avg_power_w || 0)} /{' '}
              {formatPower(selectedSession.peak_power_w || 0)}
            </strong>
            <span className="oauth-meta">Power at the car (not grid)</span>
          </div>
          <div className="identity-tile">
            <span className="identity-tile-label">Battery SoC</span>
            <strong className="mono">
              {typeof selectedSession.start_soc_percent === 'number'
                ? `${selectedSession.start_soc_percent.toFixed(1)}% → ${
                    typeof selectedSession.end_soc_percent === 'number'
                      ? `${selectedSession.end_soc_percent.toFixed(1)}%`
                      : '—'
                  }`
                : '—'}
            </strong>
          </div>
          <div className="identity-tile">
            <span className="identity-tile-label">Est. Range</span>
            <strong className="mono">
              {typeof selectedSession.start_range_km === 'number'
                ? `${selectedSession.start_range_km} km → ${
                    typeof selectedSession.end_range_km === 'number'
                      ? `${selectedSession.end_range_km} km`
                      : '—'
                  }`
                : '—'}
            </strong>
          </div>
          <div className="identity-tile">
            <span className="identity-tile-label">Vehicle / Type</span>
            <strong className="mono">
              {selectedSession.vehicle || 'Car'} · {selectedSession.charging_type || '—'}
            </strong>
          </div>
          <div className="identity-tile">
            <span className="identity-tile-label">Started / Finished</span>
            <strong className="mono">
              {formatTime(selectedSession.started_at)} →{' '}
              {selectedSession.ended_at ? formatTime(selectedSession.ended_at) : 'Active'}
            </strong>
          </div>
          <div className="identity-tile">
            <span className="identity-tile-label">Source</span>
            <strong className="mono">{selectedSession.source || '—'}</strong>
          </div>
          <div className="identity-tile identity-tile-wide">
            <span className="identity-tile-label">Session ID</span>
            <strong className="mono">{selectedSession.id}</strong>
          </div>
        </div>

        <div className="modal-actions">
          <button
            type="button"
            id="delete-session-button"
            className="btn btn-sm btn-danger"
            disabled={sessionDeleteBusy}
            onClick={() => onDeleteSession(selectedSession.id)}
          >
            {sessionDeleteBusy ? 'Deleting...' : 'Delete Session'}
          </button>
          <button
            type="button"
            className="btn btn-sm"
            onClick={onClose}
          >
            Close
          </button>
        </div>
      </div>
    </div>
  );
}
