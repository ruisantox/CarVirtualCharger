import React from 'react';
import { formatTime } from '../utils/formatters.js';

export default function LogConsole({
  filteredLogs,
  sseConnected,
  levelFilter,
  moduleFilter,
  searchQuery,
  autoScroll,
  logContainerRef,
  onLevelFilterChange,
  onModuleFilterChange,
  onSearchQueryChange,
  onToggleAutoScroll,
  onClearLogs,
}) {
  return (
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
            onChange={(e) => onLevelFilterChange(e.target.value)}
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
            onChange={(e) => onModuleFilterChange(e.target.value)}
          >
            <option value="ALL">All Modules</option>
            <option value="core">core</option>
            <option value="eebus">eebus</option>
            <option value="volvo">car volvo</option>
            <option value="tesla">car tesla</option>
            <option value="web">web</option>
          </select>

          <input
            id="log-search-input"
            type="search"
            className="text-input"
            placeholder="Search logs..."
            aria-label="Search log messages"
            value={searchQuery}
            onChange={(e) => onSearchQueryChange(e.target.value)}
          />

          <button
            type="button"
            id="log-autoscroll-toggle"
            className="btn btn-sm"
            onClick={onToggleAutoScroll}
          >
            {autoScroll ? 'Pause Scroll' : 'Resume Scroll'}
          </button>

          <button
            type="button"
            id="log-clear-button"
            className="btn btn-sm"
            onClick={onClearLogs}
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
  );
}
