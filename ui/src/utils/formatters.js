export const MAX_LOG_BUFFER = 200;

export const MONTH_NAMES = [
  'January', 'February', 'March', 'April', 'May', 'June',
  'July', 'August', 'September', 'October', 'November', 'December',
];

export function formatUptime(seconds) {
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

export function formatTime(isoString) {
  if (!isoString) return 'Never';
  const d = new Date(isoString);
  if (Number.isNaN(d.getTime())) return isoString;
  return d.toLocaleTimeString([], { hour12: false, hour: '2-digit', minute: '2-digit', second: '2-digit' });
}

export function copyTextFallback(text) {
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

export async function copyToClipboard(value, onDone) {
  if (!value) return;
  let ok = false;
  if (navigator.clipboard && window.isSecureContext) {
    try {
      await navigator.clipboard.writeText(value);
      ok = true;
    } catch {
      ok = false;
    }
  }
  if (!ok) {
    ok = copyTextFallback(value);
  }
  if (ok) {
    onDone(true);
    setTimeout(() => onDone(false), 1800);
  }
}

export function phaseChipClass(mod) {
  if (!mod || !mod.enabled) return 'status-disabled';
  if (mod.status === 'running') return 'status-running';
  if (mod.status === 'error') return 'status-error';
  if (mod.status === 'unconfigured' || mod.status === 'degraded') return 'status-unconfigured';
  return 'status-disabled';
}

export function pairingBadgeClass(state) {
  if (state === 'connected') return 'badge-ok';
  if (state === 'paired_disconnected') return 'badge-info';
  return 'badge-warn';
}

export function formatDuration(seconds) {
  if (typeof seconds !== 'number' || seconds <= 0) return '0m';
  const totalMins = Math.floor(seconds / 60);
  const h = Math.floor(totalMins / 60);
  const m = totalMins % 60;
  if (h > 0) return `${h}h ${m}m`;
  if (m > 0) return `${m}m`;
  return `${Math.floor(seconds)}s`;
}

export function formatPower(watts) {
  const w = Number(watts) || 0;
  if (w >= 1000) return `${(w / 1000).toFixed(1)} kW`;
  return `${Math.round(w)} W`;
}

export function formatPowerSource(source) {
  switch (source) {
    case 'meter':
      return 'Measured';
    case 'car_power':
      return 'Derived from Car API';
    case 'car_current_limit':
      return 'Derived from Current Limit';
    case 'configured_min':
      return 'Derived (Nominal Min)';
    default:
      return '';
  }
}

export function isHomeSession(sess) {
  if (!sess) return true;
  if (typeof sess.at_home === 'boolean' && sess.location) return sess.at_home;
  if (sess.location === 'away') return false;
  return true;
}

export function formatMonthLabel(year, monthIndex) {
  return `${MONTH_NAMES[monthIndex] || ''} ${year}`.trim();
}
