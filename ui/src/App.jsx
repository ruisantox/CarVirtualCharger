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

const MONTH_NAMES = [
  'January', 'February', 'March', 'April', 'May', 'June',
  'July', 'August', 'September', 'October', 'November', 'December',
];

function formatDuration(seconds) {
  if (typeof seconds !== 'number' || seconds <= 0) return '0m';
  const totalMins = Math.floor(seconds / 60);
  const h = Math.floor(totalMins / 60);
  const m = totalMins % 60;
  if (h > 0) return `${h}h ${m}m`;
  if (m > 0) return `${m}m`;
  return `${Math.floor(seconds)}s`;
}

function formatPower(watts) {
  const w = Number(watts) || 0;
  if (w >= 1000) return `${(w / 1000).toFixed(1)} kW`;
  return `${Math.round(w)} W`;
}

function isHomeSession(sess) {
  if (!sess) return true;
  if (typeof sess.at_home === 'boolean' && sess.location) return sess.at_home;
  if (sess.location === 'away') return false;
  return true;
}

function formatMonthLabel(year, monthIndex) {
  return `${MONTH_NAMES[monthIndex] || ''} ${year}`.trim();
}

export default function App() {
  const [status, setStatus] = useState(null);
  const [statusError, setStatusError] = useState('');
  const [copied, setCopied] = useState(false);
  const [copiedName, setCopiedName] = useState(false);
  const [pairingBusySki, setPairingBusySki] = useState('');
  const [pairFeedback, setPairFeedback] = useState(null);
  const [chargeBusy, setChargeBusy] = useState(false);
  const [chargeError, setChargeError] = useState('');
  const [victronCtrlBusy, setVictronCtrlBusy] = useState(false);
  const [victronCtrlError, setVictronCtrlError] = useState('');
  const [sessions, setSessions] = useState([]);
  const [sessionLocFilter, setSessionLocFilter] = useState('all');
  const [sessionYearFilter, setSessionYearFilter] = useState('ALL');
  const [sessionMonthFilter, setSessionMonthFilter] = useState('ALL');
  const [selectedSession, setSelectedSession] = useState(null);
  const [sessionDeleteBusy, setSessionDeleteBusy] = useState(false);
  const [sessionActionError, setSessionActionError] = useState('');
  const [oauthStatus, setOauthStatus] = useState(null);
  const [oauthRedirectUri, setOauthRedirectUri] = useState('https://my.home-assistant.io/redirect/oauth');
  const [oauthAuthUrl, setOauthAuthUrl] = useState('');
  const [oauthState, setOauthState] = useState('');
  const [oauthCodeInput, setOauthCodeInput] = useState('');
  const [oauthBusy, setOauthBusy] = useState(false);
  const [oauthFeedback, setOauthFeedback] = useState(null);
  const [directTokenInput, setDirectTokenInput] = useState('');
  const [testTokenOpen, setTestTokenOpen] = useState(false);
  const [carSetupOpen, setCarSetupOpen] = useState(null);
  const [eebusOpen, setEebusOpen] = useState(null);
  const [pollBusy, setPollBusy] = useState(false);
  const [selectedCarProvider, setSelectedCarProvider] = useState(() => {
    try {
      return window.localStorage.getItem('pfc_car_provider') || 'volvo';
    } catch {
      return 'volvo';
    }
  });
  const [carModelInput, setCarModelInput] = useState('');
  const [carModelBusy, setCarModelBusy] = useState(false);
  const [carModelFeedback, setCarModelFeedback] = useState(null);
  const carModelTouchedRef = useRef(false);
  const [activeTab, setActiveTab] = useState(() => {
    if (window.location.hash === '#guide') return 'guide';
    if (window.location.hash === '#sessions') return 'sessions';
    return 'dashboard';
  });

  const [logs, setLogs] = useState([]);
  const [sseConnected, setSseConnected] = useState(false);
  const [autoScroll, setAutoScroll] = useState(true);
  const [levelFilter, setLevelFilter] = useState('ALL');
  const [moduleFilter, setModuleFilter] = useState('ALL');
  const [searchQuery, setSearchQuery] = useState('');

  const logContainerRef = useRef(null);
  const seenIdsRef = useRef(new Set());

  useEffect(() => {
    const syncTabFromHash = () => {
      if (window.location.hash === '#guide') setActiveTab('guide');
      else if (window.location.hash === '#sessions') setActiveTab('sessions');
      else setActiveTab('dashboard');
    };
    window.addEventListener('hashchange', syncTabFromHash);
    return () => window.removeEventListener('hashchange', syncTabFromHash);
  }, []);

  const switchTab = (tab) => {
    setActiveTab(tab);
    const nextHash = tab === 'guide' ? '#guide' : tab === 'sessions' ? '#sessions' : '#dashboard';
    if (window.location.hash !== nextHash) {
      window.history.replaceState(null, '', nextHash);
    }
  };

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
          if (!carModelTouchedRef.current && typeof data?.telemetry?.car_model === 'string') {
            setCarModelInput(data.telemetry.car_model);
          }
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
    const fetchSessions = async () => {
      try {
        const res = await fetch('./api/sessions', { cache: 'no-store' });
        if (!res.ok) return;
        const data = await res.json();
        if (active && Array.isArray(data)) {
          setSessions(data);
        }
      } catch {
        // ignore transient errors
      }
    };
    fetchSessions();
    const timer = setInterval(fetchSessions, 5000);
    return () => {
      active = false;
      clearInterval(timer);
    };
  }, []);

  useEffect(() => {
    let active = true;
    const providerBase = selectedCarProvider === 'tesla' ? './api/tesla' : './api/volvo';
    const fetchOAuthStatus = async () => {
      try {
        const res = await fetch(`${providerBase}/oauth/status`, { cache: 'no-store' });
        if (!res.ok) return;
        const data = await res.json();
        if (active && data) setOauthStatus(data);
      } catch {
        // ignore transient errors
      }
    };
    fetchOAuthStatus();
    const timer = setInterval(fetchOAuthStatus, 10000);
    return () => {
      active = false;
      clearInterval(timer);
    };
  }, [selectedCarProvider]);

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
  }, [filteredLogs, autoScroll, activeTab]);

  const copyToClipboard = async (value, onDone) => {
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
  };

  const handleCopySKI = () => copyToClipboard(status?.eebus?.ski || '', setCopied);
  const handleCopyDeviceName = () =>
    copyToClipboard(status?.eebus?.device_name || 'PowerFlowCharger', setCopiedName);

  const handlePairService = async (svc) => {
    if (!svc?.ski) return;
    const ski = String(svc.ski).toLowerCase();
    setPairingBusySki(ski);
    setPairFeedback(null);
    try {
      const res = await fetch('./api/eebus/pair', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ ski: svc.ski, name: svc.name || '' }),
      });
      const payload = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(payload.error || `HTTP ${res.status}`);
      }
      setPairFeedback({
        ok: true,
        ski,
        text: `Pairing initiated for ${svc.name || ski.slice(0, 12)} — approve on Victron GX if prompted and check live logs.`,
      });
    } catch (err) {
      setPairFeedback({
        ok: false,
        ski,
        text: err instanceof Error ? err.message : 'Failed to initiate pairing',
      });
    } finally {
      setPairingBusySki('');
    }
  };

  const handleClearLogs = () => {
    setLogs([]);
  };

  const sessionYears = useMemo(() => {
    const years = new Set();
    for (const sess of sessions) {
      const d = new Date(sess.started_at);
      if (!Number.isNaN(d.getTime())) years.add(d.getFullYear());
    }
    return Array.from(years).sort((a, b) => b - a);
  }, [sessions]);

  const filteredSessions = useMemo(() => {
    return sessions.filter((sess) => {
      const home = isHomeSession(sess);
      if (sessionLocFilter === 'home' && !home) return false;
      if (sessionLocFilter === 'away' && home) return false;
      const d = new Date(sess.started_at);
      if (!Number.isNaN(d.getTime())) {
        if (sessionYearFilter !== 'ALL' && String(d.getFullYear()) !== sessionYearFilter) {
          return false;
        }
        if (sessionMonthFilter !== 'ALL' && String(d.getMonth() + 1) !== sessionMonthFilter) {
          return false;
        }
      }
      return true;
    });
  }, [sessions, sessionLocFilter, sessionYearFilter, sessionMonthFilter]);

  const sessionSummary = useMemo(() => {
    let totalWh = 0;
    let homeWh = 0;
    let awayWh = 0;
    let homeCount = 0;
    let awayCount = 0;
    let totalDurationSec = 0;
    for (const sess of filteredSessions) {
      const wh = Number(sess.energy_wh) || 0;
      totalWh += wh;
      totalDurationSec += Number(sess.duration_seconds) || 0;
      if (isHomeSession(sess)) {
        homeWh += wh;
        homeCount += 1;
      } else {
        awayWh += wh;
        awayCount += 1;
      }
    }
    const homeSharePct = totalWh > 0 ? Math.round((homeWh / totalWh) * 100) : 0;
    const avgPowerW =
      totalDurationSec > 0 && totalWh > 0 ? totalWh / (totalDurationSec / 3600) : 0;
    return {
      count: filteredSessions.length,
      homeCount,
      awayCount,
      totalKWh: totalWh / 1000,
      homeKWh: homeWh / 1000,
      awayKWh: awayWh / 1000,
      homeSharePct,
      totalDurationSec,
      avgPowerW,
    };
  }, [filteredSessions]);

  const groupedSessions = useMemo(() => {
    const map = new Map();
    for (const sess of filteredSessions) {
      const d = new Date(sess.started_at);
      const valid = !Number.isNaN(d.getTime());
      const key = valid
        ? `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}`
        : 'unknown';
      const label = valid ? formatMonthLabel(d.getFullYear(), d.getMonth()) : 'Unknown Date';
      if (!map.has(key)) {
        map.set(key, { key, label, items: [], totalWh: 0, homeWh: 0, awayWh: 0 });
      }
      const group = map.get(key);
      const wh = Number(sess.energy_wh) || 0;
      group.items.push(sess);
      group.totalWh += wh;
      if (isHomeSession(sess)) group.homeWh += wh;
      else group.awayWh += wh;
    }
    return Array.from(map.values()).sort((a, b) => b.key.localeCompare(a.key));
  }, [filteredSessions]);

  const csvExportUrl = useMemo(() => {
    const params = new URLSearchParams();
    params.set('format', 'csv');
    if (sessionLocFilter !== 'all') params.set('location', sessionLocFilter);
    if (sessionYearFilter !== 'ALL') params.set('year', sessionYearFilter);
    if (sessionMonthFilter !== 'ALL') params.set('month', sessionMonthFilter);
    return `./api/sessions?${params.toString()}`;
  }, [sessionLocFilter, sessionYearFilter, sessionMonthFilter]);

  const handleDeleteSession = async (id) => {
    if (!id || sessionDeleteBusy) return;
    setSessionDeleteBusy(true);
    setSessionActionError('');
    try {
      const res = await fetch(`./api/sessions/${encodeURIComponent(id)}`, { method: 'DELETE' });
      const data = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(data.error || `HTTP ${res.status}`);
      }
      setSessions((prev) => prev.filter((s) => s.id !== id));
      setSelectedSession(null);
    } catch (err) {
      setSessionActionError(err instanceof Error ? err.message : 'Failed to delete session');
    } finally {
      setSessionDeleteBusy(false);
    }
  };

  const handleSetCharge = async (nextActive) => {
    setChargeBusy(true);
    setChargeError('');
    try {
      const res = await fetch('./api/charge', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ active: Boolean(nextActive) }),
      });
      const payload = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(payload.error || `HTTP ${res.status}`);
      }
      setStatus((prev) =>
        prev && payload.telemetry
          ? { ...prev, telemetry: payload.telemetry }
          : prev
      );
    } catch (err) {
      setChargeError(err instanceof Error ? err.message : 'Failed to toggle home charge');
    } finally {
      setChargeBusy(false);
    }
  };

  const handleCarProviderChange = (provider) => {
    setSelectedCarProvider(provider);
    setOauthFeedback(null);
    setOauthAuthUrl('');
    setOauthState('');
    setOauthCodeInput('');
    setDirectTokenInput('');
    try {
      window.localStorage.setItem('pfc_car_provider', provider);
    } catch {
      // ignore storage errors
    }
  };

  const providerApiBase = selectedCarProvider === 'tesla' ? './api/tesla' : './api/volvo';
  const providerDisplayName = selectedCarProvider === 'tesla' ? 'Tesla' : 'Volvo';

  const handleSaveCarModel = async (e) => {
    if (e && typeof e.preventDefault === 'function') e.preventDefault();
    setCarModelBusy(true);
    setCarModelFeedback(null);
    try {
      const res = await fetch('./api/car/model', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ model: carModelInput.trim() }),
      });
      const payload = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(payload.error || `HTTP ${res.status}`);
      }
      if (payload.telemetry) {
        setStatus((prev) => (prev ? { ...prev, telemetry: payload.telemetry } : prev));
      }
      const savedModel = typeof payload.car_model === 'string' ? payload.car_model : carModelInput.trim();
      setCarModelInput(savedModel);
      carModelTouchedRef.current = false;
      setCarModelFeedback({
        ok: true,
        text: savedModel ? `Saved vehicle model: ${savedModel}` : 'Cleared custom vehicle model.',
      });
    } catch (err) {
      setCarModelFeedback({
        ok: false,
        text: err instanceof Error ? err.message : 'Failed to save vehicle model',
      });
    } finally {
      setCarModelBusy(false);
    }
  };

  const handleSaveDirectToken = async () => {
    setOauthBusy(true);
    setOauthFeedback(null);
    try {
      const res = await fetch(`${providerApiBase}/token`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ access_token: directTokenInput.trim() }),
      });
      const payload = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(payload.error || `HTTP ${res.status}`);
      }
      if (payload.oauth) setOauthStatus(payload.oauth);
      setDirectTokenInput('');
      setOauthFeedback({
        ok: true,
        text: 'Test Access Token saved! Polling Volvo Energy API v2 now — check Live Log Console (car (volvo)).',
      });
    } catch (err) {
      setOauthFeedback({
        ok: false,
        text: err instanceof Error ? err.message : 'Failed to save access token',
      });
    } finally {
      setOauthBusy(false);
    }
  };

  const handlePollNow = async () => {
    setPollBusy(true);
    try {
      await fetch('./api/volvo/poll', { method: 'POST' });
    } catch {
      // ignore transient errors; status updates automatically
    } finally {
      setTimeout(() => setPollBusy(false), 700);
    }
  };

  const handleToggleVictronControl = async () => {
    const nextEnabled = !(status?.telemetry?.victron_control_enabled === true);
    setVictronCtrlBusy(true);
    setVictronCtrlError('');
    try {
      const res = await fetch('./api/control/victron', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ enabled: nextEnabled }),
      });
      const payload = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(payload.error || `HTTP ${res.status}`);
      }
      setStatus((prev) =>
        prev && payload.telemetry
          ? { ...prev, telemetry: payload.telemetry }
          : prev
      );
    } catch (err) {
      setVictronCtrlError(err instanceof Error ? err.message : 'Failed to toggle Victron ESS control');
    } finally {
      setVictronCtrlBusy(false);
    }
  };

  const handleGenerateOAuthUrl = async () => {
    setOauthBusy(true);
    setOauthFeedback(null);
    try {
      const q = new URLSearchParams({ redirect_uri: oauthRedirectUri.trim() });
      const res = await fetch(`${providerApiBase}/oauth/url?${q.toString()}`, { cache: 'no-store' });
      const payload = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(payload.error || `HTTP ${res.status}`);
      }
      setOauthAuthUrl(payload.auth_url || '');
      setOauthState(payload.state || '');
      setOauthFeedback({
        ok: true,
        text: 'Login link ready. Open it, sign in with Volvo ID, then paste the redirected URL (or ?code=...) below.',
      });
    } catch (err) {
      setOauthFeedback({
        ok: false,
        text: err instanceof Error ? err.message : 'Failed to build OAuth2 login URL',
      });
    } finally {
      setOauthBusy(false);
    }
  };

  const handleExchangeOAuthCode = async () => {
    setOauthBusy(true);
    setOauthFeedback(null);
    try {
      const res = await fetch(`${providerApiBase}/oauth/exchange`, {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          code: oauthCodeInput.trim(),
          redirect_uri: oauthRedirectUri.trim(),
          state: oauthState,
        }),
      });
      const payload = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(payload.error || `HTTP ${res.status}`);
      }
      if (payload.oauth) setOauthStatus(payload.oauth);
      setOauthCodeInput('');
      setOauthAuthUrl('');
      setOauthState('');
      setOauthFeedback({
        ok: true,
        text: `Car ${providerDisplayName} account connected! Refresh token saved to /data/${selectedCarProvider}_token.json.`,
      });
    } catch (err) {
      setOauthFeedback({
        ok: false,
        text: err instanceof Error ? err.message : 'Failed to exchange authorization code',
      });
    } finally {
      setOauthBusy(false);
    }
  };

  const handleClearToken = async () => {
    setOauthBusy(true);
    setOauthFeedback(null);
    try {
      const res = await fetch(`${providerApiBase}/token`, { method: 'DELETE' });
      const payload = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(payload.error || `HTTP ${res.status}`);
      }
      if (payload.oauth) setOauthStatus(payload.oauth);
      setOauthCodeInput('');
      setOauthAuthUrl('');
      setOauthState('');
      setDirectTokenInput('');
      setOauthFeedback({
        ok: true,
        text: `Stored ${providerDisplayName} tokens cleared from memory and /data/${selectedCarProvider}_token.json.`,
      });
    } catch (err) {
      setOauthFeedback({
        ok: false,
        text: err instanceof Error ? err.message : 'Failed to clear stored tokens',
      });
    } finally {
      setOauthBusy(false);
    }
  };

  const eebus = status?.eebus || {};
  const telemetry = status?.telemetry || {};
  const modules = status?.modules || {};
  const service = status?.service || {};

  const deviceName = eebus.device_name || 'PowerFlowCharger';
  const mdnsName = eebus.mdns_service_name || deviceName;
  const brandName = eebus.brand || 'PowerFlow';
  const modelName = eebus.model || 'DataEVChargerV1';
  const serialNumber = eebus.serial || 'PFC-000001';
  const deviceType = eebus.device_type || 'ChargingStation';

  const phase1 = modules.phase1_eebus;
  const phase2 = modules.phase2_volvo;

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

  const activeBrand = telemetry.car_brand || (selectedCarProvider === 'tesla' ? 'Tesla' : 'Volvo');
  const activeModel = (telemetry.car_model || '').trim();
  const carHeroName = activeModel ? `${activeBrand} ${activeModel}` : activeBrand;
  const carModelPlaceholder =
    activeBrand === 'Tesla' ? 'e.g. Model 3, Model Y' : 'e.g. V60, XC40, EX30';

  const victronControlEnabled = telemetry.victron_control_enabled === true;
  const pendingPeerCount = Array.isArray(eebus.pending_peers) ? eebus.pending_peers.length : 0;
  const isEebusExpanded = eebusOpen !== null ? eebusOpen : eebus.pairing_state !== 'connected' || pendingPeerCount > 0;
  const isCarSetupExpanded = carSetupOpen !== null ? carSetupOpen : !oauthStatus?.configured;

  return (
    <div className="app-shell">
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
          onClick={() => switchTab('dashboard')}
        >
          Dashboard
        </button>
        <button
          type="button"
          id="tab-sessions"
          className={`nav-tab ${activeTab === 'sessions' ? 'active' : ''}`}
          aria-current={activeTab === 'sessions' ? 'page' : undefined}
          onClick={() => switchTab('sessions')}
        >
          Sessions
          {sessions.length > 0 && <span className="nav-tab-count">{sessions.length}</span>}
        </button>
        <button
          type="button"
          id="tab-guide"
          className={`nav-tab ${activeTab === 'guide' ? 'active' : ''}`}
          aria-current={activeTab === 'guide' ? 'page' : undefined}
          onClick={() => switchTab('guide')}
        >
          How It Works &amp; Pairing Guide
        </button>
      </nav>

      {statusError && (
        <div className="banner-error" role="alert" id="api-error-banner">
          <span>API connection issue ({statusError}). Retrying every 2s...</span>
        </div>
      )}

      {activeTab === 'dashboard' ? (
        <>
          <section className="panel car-hero-bar" aria-label="Car Charger Web">
            <div className="car-hero-left">
              <div className="section-label">Car Charger Web</div>
              <div className="car-hero-title-row">
                <h2 className="car-hero-title" id="car-hero-name">{carHeroName}</h2>
                <div className="car-hero-badges">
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
                  <span
                    className={`status-badge ${
                      telemetry.home_charging_active
                        ? 'badge-ok'
                        : telemetry.public_charger_ignored
                          ? 'badge-warn'
                          : 'badge-muted'
                    }`}
                  >
                    <span className="dot" />
                    <span>
                      {telemetry.home_charging_active
                        ? 'Charging'
                        : telemetry.public_charger_ignored
                          ? 'Charging Away'
                          : 'Standby'}
                    </span>
                  </span>
                  {hasSoc && (
                    <span className="status-badge badge-info">
                      <span className="dot" />
                      <span>{socValue.toFixed(0)}% SoC</span>
                    </span>
                  )}
                  {typeof telemetry.electric_range_km === 'number' && (
                    <span className="status-badge badge-muted">
                      <span>{telemetry.electric_range_km} km</span>
                    </span>
                  )}
                </div>
              </div>
              <p className="car-hero-meta">
                {activeModel
                  ? `Connected via ${activeBrand} API · ${carStatusLabel}`
                  : `Connected via ${activeBrand} API · Set your vehicle model in Car Account Setup`}
              </p>
            </div>
            <div className="car-hero-actions">
              {!activeModel && (
                <button
                  type="button"
                  id="set-car-model-link"
                  className="btn btn-sm"
                  onClick={() => {
                    setCarSetupOpen(true);
                    setTimeout(() => {
                      document.getElementById('car-model-input')?.focus();
                    }, 50);
                  }}
                >
                  Set Model
                </button>
              )}
              <button
                type="button"
                id="hero-poll-car-button"
                className="btn btn-sm"
                onClick={handlePollNow}
                disabled={pollBusy || !phase2?.enabled}
              >
                {pollBusy ? 'Polling…' : 'Poll Car Now'}
              </button>
            </div>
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
                  {carHeroName}: {telemetry.charger_connection_status || 'N/A'} /{' '}
                  {telemetry.charging_status || 'N/A'}
                </span>
                <span>
                  Car poll: {formatTime(telemetry.last_volvo_poll_at)}
                  {telemetry.car_poll_mode ? ` (${telemetry.car_poll_mode}${telemetry.car_poll_mode === 'idle' ? ' · 15m' : ''})` : ''}
                </span>
                <button
                  type="button"
                  id="poll-car-now-button"
                  className="btn btn-sm"
                  onClick={handlePollNow}
                  disabled={pollBusy || !phase2?.enabled}
                >
                  {pollBusy ? 'Polling…' : 'Poll Car Now'}
                </button>
                {telemetry.last_volvo_error && (
                  <span className="poll-error">{telemetry.last_volvo_error}</span>
                )}
              </div>
            </article>

            <article className="panel metric-card">
              <div className="metric-header">
                <span className="metric-title">Car Battery SoC</span>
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
                      ? `Awaiting ${carHeroName} state`
                      : `Car module disabled (${carHeroName})`}
                </span>
                {typeof telemetry.target_soc_percent === 'number' && (
                  <span>Target SoC: {telemetry.target_soc_percent}%</span>
                )}
                {typeof telemetry.estimated_charge_minutes === 'number' && (
                  <span>ETA: {telemetry.estimated_charge_minutes} min</span>
                )}
              </div>
            </article>
          </section>

          <section className="panel charge-control-bar" aria-label="Home Charging Control">
            <div className="charge-control-info">
              <div className="section-label">Home Session (No GPS) &amp; Controller Mode</div>
              <div className="charge-control-title-row">
                <strong>
                  {telemetry.home_charging_active
                    ? 'Charging at Home'
                    : telemetry.manual_home_charge
                      ? 'At Home (Paused / Waiting)'
                      : 'Not Marked at Home'}
                </strong>
                <span
                  className={`status-badge ${
                    telemetry.home_charging_active
                      ? 'badge-ok'
                      : telemetry.manual_home_charge
                        ? 'badge-info'
                        : 'badge-muted'
                  }`}
                >
                  <span className="dot" />
                  <span>{telemetry.manual_home_charge ? 'At Home: ON' : 'At Home: OFF'}</span>
                </span>
                <span
                  className={`status-badge ${
                    victronControlEnabled ? 'badge-info' : 'badge-warn'
                  }`}
                >
                  <span className="dot" />
                  <span>
                    {victronControlEnabled ? 'Victron ESS Control: ON' : 'External Controlled'}
                  </span>
                </span>
              </div>
              <p className="charge-control-desc">
                Press <strong>Charge</strong> when plugged in at home (no GPS needed). If an
                external controller pauses charging, the home session stays armed until you press{' '}
                <strong>Off</strong>. Victron GX always sees the charger regardless of mode.
              </p>
              <div className="victron-ref-box">
                <strong>Victron ESS Reference:</strong>{' '}
                {victronControlEnabled
                  ? 'Victron ESS control enabled — monitoring Car API (read-only on Volvo Energy API v2).'
                  : 'Default is External Controlled (e.g. Frank Energie). '}
                {typeof telemetry.last_victron_limit_w === 'number'
                  ? `Last GX limit: ${Math.round(telemetry.last_victron_limit_w)} W.`
                  : 'When enabled in the future, Victron ESS would send power/current limits (0 W to pause, min–max W to charge).'}
                {telemetry.last_victron_command_note ? ` ${telemetry.last_victron_command_note}` : ''}
              </div>
              {chargeError && <span className="poll-error">{chargeError}</span>}
              {victronCtrlError && <span className="poll-error">{victronCtrlError}</span>}
            </div>
            <div className="charge-control-actions">
              <div className="charge-btn-pair">
                <button
                  type="button"
                  id="charge-on-button"
                  className={`btn btn-charge ${telemetry.manual_home_charge ? 'btn-charge-active' : ''}`}
                  onClick={() => handleSetCharge(true)}
                  disabled={chargeBusy || Boolean(telemetry.manual_home_charge)}
                >
                  {chargeBusy && !telemetry.manual_home_charge ? 'Updating…' : 'Charge'}
                </button>
                <button
                  type="button"
                  id="charge-off-button"
                  className={`btn btn-charge-off ${!telemetry.manual_home_charge ? 'btn-charge-off-active' : ''}`}
                  onClick={() => handleSetCharge(false)}
                  disabled={chargeBusy || !telemetry.manual_home_charge}
                >
                  {chargeBusy && telemetry.manual_home_charge ? 'Updating…' : 'Off'}
                </button>
              </div>
              <button
                type="button"
                id="victron-control-button"
                className={`btn btn-sm ${victronControlEnabled ? 'btn-ctrl-on' : 'btn-ctrl-off'}`}
                onClick={handleToggleVictronControl}
                disabled={victronCtrlBusy}
              >
                {victronCtrlBusy
                  ? 'Updating…'
                  : victronControlEnabled
                    ? 'Controller: Victron ESS'
                    : 'Controller: External (Default)'}
              </button>
            </div>
          </section>

          <section className="panel oauth-panel" aria-label="Car Account Setup">
            <div className="collapsible-header">
              <div className="collapsible-title-group">
                <span className="log-toolbar-title">Car Account Setup</span>
                <select
                  id="car-provider-select"
                  className="select-input"
                  aria-label="Select car brand"
                  value={selectedCarProvider}
                  onChange={(e) => handleCarProviderChange(e.target.value)}
                >
                  <option value="volvo">Volvo (Energy API v2)</option>
                  <option value="tesla">Tesla (Fleet API)</option>
                </select>
                <span
                  className={`status-badge ${
                    oauthStatus?.configured
                      ? 'badge-ok'
                      : oauthStatus?.has_client_creds
                        ? 'badge-warn'
                        : 'badge-muted'
                  }`}
                >
                  <span className="dot" />
                  <span>
                    {oauthStatus?.configured
                      ? oauthStatus?.has_refresh_token
                        ? 'Connected (OAuth2)'
                        : 'Connected (Test Token)'
                      : oauthStatus?.has_client_creds
                        ? 'Login Needed'
                        : 'Setup Needed'}
                  </span>
                </span>
              </div>
              <button
                type="button"
                className="btn btn-sm"
                onClick={() => setCarSetupOpen(!isCarSetupExpanded)}
              >
                {isCarSetupExpanded ? 'Hide' : 'Configure'}
              </button>
            </div>

            {isCarSetupExpanded && (
              selectedCarProvider === 'volvo' || selectedCarProvider === 'tesla' ? (
                <>
                  <form className="car-model-row" onSubmit={handleSaveCarModel}>
                    <div className="oauth-field">
                      <label htmlFor="car-model-input">
                        {providerDisplayName} Vehicle Model
                      </label>
                      <div className="oauth-input-row">
                        <input
                          id="car-model-input"
                          type="text"
                          className="text-input oauth-input"
                          maxLength={64}
                          value={carModelInput}
                          onChange={(e) => {
                            carModelTouchedRef.current = true;
                            setCarModelInput(e.target.value);
                            if (carModelFeedback) setCarModelFeedback(null);
                          }}
                          placeholder={carModelPlaceholder}
                        />
                        <button
                          type="submit"
                          id="save-car-model-button"
                          className="btn btn-sm btn-charge-active"
                          disabled={carModelBusy}
                        >
                          {carModelBusy ? 'Saving…' : 'Save Model'}
                        </button>
                      </div>
                      {carModelFeedback && (
                        <div className={`pair-feedback ${carModelFeedback.ok ? 'pair-feedback-ok' : 'pair-feedback-err'}`}>
                          {carModelFeedback.text}
                        </div>
                      )}
                    </div>
                  </form>
                  <p className="charge-control-desc">
                    {selectedCarProvider === 'tesla' ? (
                      <>
                        Connect with <strong>OAuth2</strong>: set <code>enable_tesla: true</code>,{' '}
                        <code>tesla_vin</code>, <code>tesla_region</code> (<code>eu</code> /{' '}
                        <code>na</code> / <code>ap</code> / <code>cn</code>),{' '}
                        <code>tesla_client_id</code>, and <code>tesla_client_secret</code> in Home
                        Assistant Configuration (leave <code>tesla_refresh_token</code> blank), then
                        authorize your Tesla account below.
                      </>
                    ) : (
                      <>
                        Connect with <strong>OAuth2</strong>: set <code>enable_volvo: true</code>,{' '}
                        <code>volvo_vin</code>, <code>volvo_api_key</code>,{' '}
                        <code>volvo_client_id</code>, and <code>volvo_client_secret</code> in Home
                        Assistant Configuration (leave <code>volvo_refresh_token</code> blank), then
                        authorize your Volvo ID below.
                      </>
                    )}
                  </p>
                  <div className="oauth-grid">
                    <div className="oauth-field">
                      <label htmlFor="oauth-redirect-uri">
                        Redirect URI (must match {providerDisplayName} Developer Portal)
                      </label>
                      <div className="oauth-input-row">
                        <input
                          id="oauth-redirect-uri"
                          type="text"
                          className="text-input oauth-input"
                          value={oauthRedirectUri}
                          onChange={(e) => setOauthRedirectUri(e.target.value)}
                          placeholder="https://my.home-assistant.io/redirect/oauth"
                        />
                        <button
                          type="button"
                          className="btn btn-sm"
                          onClick={handleGenerateOAuthUrl}
                          disabled={oauthBusy || !oauthStatus?.has_client_creds}
                        >
                          Generate Login Link
                        </button>
                      </div>
                    </div>
                    {oauthAuthUrl && (
                      <div className="oauth-link-row">
                        <a
                          href={oauthAuthUrl}
                          target="_blank"
                          rel="noreferrer"
                          className="btn btn-sm btn-ctrl-on"
                        >
                          Open {providerDisplayName} Login ↗
                        </a>
                        <span className="oauth-meta">
                          After signing in, copy the full URL from your browser address bar and paste it below.
                        </span>
                      </div>
                    )}
                    <div className="oauth-field">
                      <label htmlFor="oauth-code-input">Redirected Callback URL or Authorization Code</label>
                      <div className="oauth-input-row">
                        <input
                          id="oauth-code-input"
                          type="text"
                          className="text-input oauth-input"
                          value={oauthCodeInput}
                          onChange={(e) => setOauthCodeInput(e.target.value)}
                          placeholder="Paste https://my.home-assistant.io/redirect/oauth?code=...&state=..."
                        />
                        <button
                          type="button"
                          className="btn btn-sm btn-charge-active"
                          onClick={handleExchangeOAuthCode}
                          disabled={oauthBusy || !oauthCodeInput.trim() || !oauthStatus?.has_client_creds}
                        >
                          {oauthBusy ? 'Connecting…' : 'Connect Car Account'}
                        </button>
                      </div>
                    </div>

                    <div className="collapsible-sub">
                      <button
                        type="button"
                        className="btn btn-sm collapsible-sub-toggle"
                        onClick={() => setTestTokenOpen((prev) => !prev)}
                      >
                        {testTokenOpen ? 'Hide Test Access Token' : 'Test Access Token (optional override)'}
                      </button>
                      {testTokenOpen && (
                        <div className="oauth-field">
                          <label htmlFor="volvo-direct-token-input">
                            {selectedCarProvider === 'tesla' ? (
                              <>If filled, PowerFlowCharger uses this Tesla Fleet API access token directly.</>
                            ) : (
                              <>
                                If filled, PowerFlowCharger uses this token directly (grab one at{' '}
                                <a
                                  href="https://developer.volvocars.com/apis/test-access-tokens/"
                                  target="_blank"
                                  rel="noreferrer"
                                >
                                  Volvo Test Access Tokens ↗
                                </a>
                                ).
                              </>
                            )}
                          </label>
                          <div className="oauth-input-row">
                            <input
                              id="volvo-direct-token-input"
                              type="password"
                              className="text-input oauth-input"
                              value={directTokenInput}
                              onChange={(e) => setDirectTokenInput(e.target.value)}
                              placeholder="Paste access token (with or without Bearer prefix)"
                            />
                            <button
                              type="button"
                              className="btn btn-sm btn-charge-active"
                              onClick={handleSaveDirectToken}
                              disabled={oauthBusy || !directTokenInput.trim()}
                            >
                              {oauthBusy ? 'Saving…' : 'Use Token & Poll'}
                            </button>
                          </div>
                        </div>
                      )}
                    </div>

                    {oauthStatus?.configured && (
                      <div className="oauth-link-row">
                        <button
                          type="button"
                          id="clear-car-token-button"
                          className="btn btn-sm"
                          onClick={handleClearToken}
                          disabled={oauthBusy}
                        >
                          {oauthBusy ? 'Clearing…' : 'Disconnect / Clear Token'}
                        </button>
                        <span className="oauth-meta">
                          Removes stored tokens from memory and <code>/data/{selectedCarProvider}_token.json</code>.
                        </span>
                      </div>
                    )}

                    {oauthFeedback && (
                      <div className={`pair-feedback ${oauthFeedback.ok ? 'pair-feedback-ok' : 'pair-feedback-err'}`}>
                        {oauthFeedback.text}
                      </div>
                    )}
                  </div>
                </>
              ) : (
                <div className="oauth-experimental-box">
                  <p className="charge-control-desc">
                    <strong>Tesla (Experimental)</strong> — UI preview only; backend adapter is not
                    active yet. When enabled, connecting Tesla via the official{' '}
                    <strong>Tesla Fleet API</strong> will require:
                  </p>
                  <ul className="oauth-req-list">
                    <li><code>TESLA_VIN</code> — Your vehicle VIN</li>
                    <li><code>TESLA_CLIENT_ID</code> &amp; <code>TESLA_CLIENT_SECRET</code> — From Tesla Developer Portal</li>
                    <li><code>TESLA_REGION</code> — Regional Fleet API endpoint (<code>eu</code> / <code>na</code> / <code>ap</code>)</li>
                    <li>OAuth2 scopes: <code>openid offline_access vehicle_device_data vehicle_charging_cmds</code></li>
                    <li>Virtual key paired to the vehicle (required by Tesla for charge start/stop &amp; amp commands)</li>
                  </ul>
                </div>
              )
            )}
          </section>

          <section className="panel pairing-card" aria-label="EEBUS Pairing">
            <div className="collapsible-header">
              <div className="collapsible-title-group">
                <span className="log-toolbar-title">EEBUS SHIP / SPINE Endpoint</span>
                <span
                  id="victron-pairing-badge"
                  className={`status-badge ${pairingBadgeClass(eebus.pairing_state)}`}
                >
                  <span className="dot" />
                  <span>{eebus.pairing_label || 'Waiting for Pairing'}</span>
                </span>
                {pendingPeerCount > 0 && (
                  <span className="status-badge badge-warn">
                    <span className="dot" />
                    <span>{pendingPeerCount} pending</span>
                  </span>
                )}
              </div>
              <button
                type="button"
                className="btn btn-sm"
                onClick={() => setEebusOpen(!isEebusExpanded)}
              >
                {isEebusExpanded ? 'Hide' : 'Details'}
              </button>
            </div>

            {isEebusExpanded && (
              <>
                <div className="pairing-top">
                  <div className="pairing-main">
                    <div className="device-identity-callout" aria-label="Device name advertised to EEBUS EMS">
                      <div className="callout-label">Look for this device in your EEBUS EMS (e.g. Victron GX → Settings → EEBUS)</div>
                      <div className="callout-row">
                        <div className="callout-name-group">
                          <span className="callout-device-name" id="eebus-device-name">
                            {deviceName}
                          </span>
                          <span className="status-badge badge-info">
                            <span className="dot" />
                            <span>{deviceType}</span>
                          </span>
                        </div>
                        <button
                          type="button"
                          id="copy-name-button"
                          className={`btn btn-sm ${copiedName ? 'btn-copied' : ''}`}
                          onClick={handleCopyDeviceName}
                        >
                          {copiedName ? 'Copied Name' : 'Copy Name'}
                        </button>
                      </div>
                      <div className="callout-meta">
                        Brand: <strong className="mono">{brandName}</strong> · Model:{' '}
                        <strong className="mono">{modelName}</strong> · mDNS:{' '}
                        <strong className="mono">_ship._tcp</strong>
                      </div>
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

                  <div className="pairing-side">
                    <div className="meta-item">
                      <span>SHIP ID:</span>
                      <strong className="mono">{eebus.ship_id || '—'}</strong>
                    </div>
                    <button
                      type="button"
                      id="open-guide-button"
                      className="btn btn-sm"
                      onClick={() => switchTab('guide')}
                    >
                      Pairing Guide →
                    </button>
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

                {Array.isArray(eebus.pending_peers) && eebus.pending_peers.length > 0 && (
                  <div className="discovered-section" aria-label="Pending Trust Requests">
                    <div className="section-label">Pending Trust Requests (Manual Approval)</div>
                    <div className="discovered-list">
                      {eebus.pending_peers.map((peer) => {
                        const skiKey = String(peer.ski || '').toLowerCase();
                        const isBusy = pairingBusySki === skiKey;
                        return (
                          <div className="discovered-row pending-row" key={peer.ski}>
                            <div className="discovered-info">
                              <div className="discovered-name">
                                <strong>{peer.ship_id || 'Incoming EEBUS Device'}</strong>
                                <span className="discovered-meta">Waiting for approval</span>
                              </div>
                              <code className="discovered-ski">{peer.ski}</code>
                            </div>
                            <button
                              type="button"
                              className="btn btn-sm btn-charge-active"
                              onClick={() => handlePairService({ ski: peer.ski, name: peer.ship_id || '' })}
                              disabled={!peer.ski || isBusy}
                            >
                              {isBusy ? 'Approving…' : 'Trust / Approve'}
                            </button>
                          </div>
                        );
                      })}
                    </div>
                  </div>
                )}

                {Array.isArray(eebus.discovered_services) && eebus.discovered_services.length > 0 && (
                  <div className="discovered-section" aria-label="Discovered EEBUS Devices">
                    <div className="section-label">Discovered EEBUS Devices (mDNS)</div>
                    <div className="discovered-list">
                      {eebus.discovered_services.map((svc) => {
                        const skiKey = String(svc.ski || '').toLowerCase();
                        const isConnected = (eebus.connected_peers || []).some(
                          (peer) => String(peer.ski || '').toLowerCase() === skiKey && peer.connected
                        );
                        const isBusy = pairingBusySki === skiKey;
                        return (
                          <div className="discovered-row" key={svc.ski || svc.name}>
                            <div className="discovered-info">
                              <div className="discovered-name">
                                <strong>{svc.name || 'Unknown EEBUS Device'}</strong>
                                <span className="discovered-meta">
                                  {[svc.brand, svc.model, svc.type].filter(Boolean).join(' · ') || 'EEBUS peer'}
                                </span>
                              </div>
                              <code className="discovered-ski">{svc.ski || '—'}</code>
                            </div>
                            <button
                              type="button"
                              className={`btn btn-sm ${isConnected ? 'btn-copied' : ''}`}
                              onClick={() => handlePairService(svc)}
                              disabled={!svc.ski || isBusy}
                            >
                              {isBusy ? 'Connecting…' : isConnected ? 'Connected' : 'Pair / Connect'}
                            </button>
                          </div>
                        );
                      })}
                    </div>
                    {pairFeedback && (
                      <div className={`pair-feedback ${pairFeedback.ok ? 'pair-feedback-ok' : 'pair-feedback-err'}`}>
                        {pairFeedback.text}
                      </div>
                    )}
                  </div>
                )}
              </>
            )}
          </section>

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
                onClick={() => switchTab('sessions')}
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
                          onClick={() => {
                            setSessionActionError('');
                            setSelectedSession(sess);
                          }}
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
        </>
      ) : activeTab === 'sessions' ? (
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
                  onClick={() => setSessionLocFilter('all')}
                >
                  All
                </button>
                <button
                  type="button"
                  id="sessions-filter-home"
                  className={`seg-btn ${sessionLocFilter === 'home' ? 'active' : ''}`}
                  onClick={() => setSessionLocFilter('home')}
                >
                  Home
                </button>
                <button
                  type="button"
                  id="sessions-filter-away"
                  className={`seg-btn ${sessionLocFilter === 'away' ? 'active' : ''}`}
                  onClick={() => setSessionLocFilter('away')}
                >
                  Away / Public
                </button>
              </div>

              <select
                id="sessions-year-filter"
                className="select-input"
                aria-label="Filter sessions by year"
                value={sessionYearFilter}
                onChange={(e) => setSessionYearFilter(e.target.value)}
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
                onChange={(e) => setSessionMonthFilter(e.target.value)}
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
                            onClick={() => {
                              setSessionActionError('');
                              setSelectedSession(sess);
                            }}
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
      ) : (
        <main id="guide-page" className="guide-stack" aria-label="How It Works and Pairing Guide">
          <section className="panel guide-card">
            <div className="section-label">EEBUS Device Identity</div>
            <div className="guide-card-header">
              <h2>What Your EEBUS EMS Will See</h2>
              <span className="status-badge badge-info">
                <span className="dot" />
                <span>Live from /api/status</span>
              </span>
            </div>
            <p className="guide-lead">
              When an EEBUS Energy Management System (for example, Victron GX) scans the local
              network over mDNS (<code>_ship._tcp</code>), match these exact identity fields before
              approving the pairing request.
            </p>

            <div className="guide-identity-grid">
              <div className="identity-tile">
                <span className="identity-tile-label">Device Name (mDNS)</span>
                <div className="identity-tile-value-row">
                  <strong className="mono">{deviceName}</strong>
                  <button
                    type="button"
                    className={`btn btn-sm ${copiedName ? 'btn-copied' : ''}`}
                    onClick={handleCopyDeviceName}
                  >
                    {copiedName ? 'Copied' : 'Copy'}
                  </button>
                </div>
              </div>
              <div className="identity-tile">
                <span className="identity-tile-label">Brand &amp; Model</span>
                <strong className="mono">
                  {brandName} / {modelName}
                </strong>
              </div>
              <div className="identity-tile">
                <span className="identity-tile-label">Device Type</span>
                <strong className="mono">{deviceType}</strong>
              </div>
              <div className="identity-tile">
                <span className="identity-tile-label">mDNS Service / Serial</span>
                <strong className="mono">
                  {mdnsName} · {serialNumber}
                </strong>
              </div>
              <div className="identity-tile identity-tile-wide">
                <span className="identity-tile-label">SHIP ID</span>
                <strong className="mono">{eebus.ship_id || '—'}</strong>
              </div>
              <div className="identity-tile identity-tile-wide">
                <span className="identity-tile-label">Subject Key Identifier (SKI)</span>
                <div className="identity-tile-value-row">
                  <code className="ski-box ski-box-fill">
                    {eebus.ski_formatted || eebus.ski || 'Initializing certificate...'}
                  </code>
                  <button
                    type="button"
                    className={`btn btn-sm ${copied ? 'btn-copied' : ''}`}
                    onClick={handleCopySKI}
                    disabled={!eebus.ski}
                  >
                    {copied ? 'Copied SKI' : 'Copy SKI'}
                  </button>
                </div>
              </div>
            </div>

            <div className="guide-note">
              <strong>Customizing the name:</strong> Set <code>EEBUS_DEVICE_NAME</code> in your{' '}
              <code>.env</code>, <code>docker-compose.yml</code>, or Home Assistant add-on options
              (1–63 bytes). Renaming does <strong>not</strong> change your persisted SKI stored in{' '}
              <code>/data/eebus-cert.pem</code>.
            </div>
          </section>

          <section className="panel guide-card">
            <div className="section-label">Step-by-Step Setup</div>
            <h2>4-Step EEBUS EMS Pairing Walkthrough</h2>
            <ol className="guide-steps">
              <li className="guide-step">
                <span className="step-num">1</span>
                <div>
                  <strong>Connect to the same LAN with host networking</strong>
                  <p>
                    Run the container with <code>network_mode: host</code> (or Home Assistant OS{' '}
                    <code>host_network: true</code>) so mDNS discovery (<code>UDP 5353</code>) and
                    the SHIP TLS WebSocket server (<code>TCP {eebus.port || 4712}</code>) are
                    reachable directly from your EEBUS EMS (e.g. Victron GX).
                  </p>
                </div>
              </li>
              <li className="guide-step">
                <span className="step-num">2</span>
                <div>
                  <strong>Open EEBUS settings on your EMS</strong>
                  <p>
                    On your EMS interface, open its EEBUS pairing or discovery menu to inspect
                    charging stations on the local subnet (for example, on Victron GX with Venus OS
                    v3.80+, navigate to <code>Settings → EEBUS</code>).
                  </p>
                </div>
              </li>
              <li className="guide-step">
                <span className="step-num">3</span>
                <div>
                  <strong>Locate {deviceName} and verify the SKI</strong>
                  <p>
                    Look for <strong className="mono">{deviceName}</strong> ({brandName} {modelName}{' '}
                    · {deviceType}). Confirm the first and last hex groups match the SKI shown on
                    this page.
                  </p>
                </div>
              </li>
              <li className="guide-step">
                <span className="step-num">4</span>
                <div>
                  <strong>Approve / Trust the pairing request</strong>
                  <p>
                    {eebus.auto_accept
                      ? 'With EEBUS_AUTO_ACCEPT=true, PowerFlowCharger automatically approves incoming SHIP trust requests and updates the Dashboard badge to Paired / Connected.'
                      : 'With EEBUS_AUTO_ACCEPT=false (manual mode), approve the incoming request in your EMS and click Trust / Approve under Pending Trust Requests on the Dashboard.'}
                  </p>
                </div>
              </li>
            </ol>
          </section>

          <section className="panel guide-card">
            <div className="section-label">Architecture Overview</div>
            <h2>How PowerFlowCharger Works</h2>
            <div className="flow-diagram" role="img" aria-label="Telemetry pipeline from Car API and manual Charge button through EEBUS bridge to EEBUS EMS">
              <div className="flow-stack">
                <div className="flow-node">
                  <div className="flow-node-title">Car API (Volvo)</div>
                  <div className="flow-node-sub">Adaptive poll · Plugged, Status, SoC %</div>
                </div>
                <div className="flow-node">
                  <div className="flow-node-title">Home Charge Button</div>
                  <div className="flow-node-sub">Manual at-home session toggle</div>
                </div>
              </div>
              <div className="flow-arrow" aria-hidden="true">→</div>
              <div className="flow-node flow-node-accent">
                <div className="flow-node-title">Home Session State</div>
                <div className="flow-node-sub">Marks charging at home</div>
              </div>
              <div className="flow-arrow" aria-hidden="true">→</div>
              <div className="flow-node">
                <div className="flow-node-title">EEBUS SHIP/SPINE</div>
                <div className="flow-node-sub">TLS WebSocket :{eebus.port || 4712}</div>
              </div>
              <div className="flow-arrow" aria-hidden="true">→</div>
              <div className="flow-node">
                <div className="flow-node-title">EEBUS EMS</div>
                <div className="flow-node-sub">e.g. Victron GX / VRM</div>
              </div>
            </div>

            <div className="guide-grid">
              <article className="guide-subcard">
                <div className="guide-subcard-title">EEBUS EVSE Core (Always Active)</div>
                <p>
                  Generates and persists an ECDSA P-256 certificate in <code>/data</code> so your
                  SKI never changes across restarts. Announces an <code>EVSE</code> entity (
                  <code>[1]</code>: <code>EVSECC</code>, <code>MPC</code>) and an <code>EV</code>{' '}
                  entity (<code>[1,1]</code>: <code>EVCC</code>, <code>EVCEM</code>,{' '}
                  <code>EVSOC</code>). When no car module is enabled, it stays visible and reports{' '}
                  <strong>Standby / 0 W</strong> so pairing can be verified immediately.
                </p>
              </article>
              <article className="guide-subcard">
                <div className="guide-subcard-title">Car API — Volvo (Optional)</div>
                <p>
                  Currently implemented for <strong>Volvo Energy API v2</strong>. Uses adaptive
                  polling (<code>60s</code> active / <code>15m</code> idle) for{' '}
                  <code>chargerConnectionStatus</code>, <code>chargingSystemStatus</code>,{' '}
                  <code>chargingPower</code>, battery SoC %, target SoC, ETA, and range. Rotated
                  OAuth2 refresh tokens are saved atomically to <code>/data/volvo_token.json</code>.
                </p>
              </article>
              <article className="guide-subcard">
                <div className="guide-subcard-title">Home Charging Session Button</div>
                <p>
                  Plug in your car and press <strong>Charge</strong> on the Dashboard to mark a home
                  charging session. Press <strong>Off</strong> when finished to return to Standby.
                </p>
              </article>
            </div>
          </section>

          <section className="guide-two-col">
            <article className="panel guide-card">
              <div className="section-label">Home Detection</div>
              <h2>Knowing When You Are Charging at Home</h2>
              <p>
                Cloud car APIs report charging status wherever your car is plugged in — including
                public chargers away from home. Use the <strong>Charge</strong> button on the
                Dashboard to explicitly mark a session as charging at home.
              </p>
              <div className="rule-example">
                <strong>Workflow:</strong> Plug in at home → start charging → press{' '}
                <strong>Charge</strong>. PowerFlowCharger reports an active home charging session
                to your EEBUS EMS (e.g. Victron GX). When finished, press <strong>Off</strong>.
              </div>
            </article>

            <article className="panel guide-card">
              <div className="section-label">Storage &amp; Networking</div>
              <h2>Persistence (<code>/data</code>) &amp; Deployment Notes</h2>
              <table className="data-table">
                <thead>
                  <tr>
                    <th>File</th>
                    <th>Purpose</th>
                  </tr>
                </thead>
                <tbody>
                  <tr>
                    <td className="mono">eebus-cert.pem</td>
                    <td>Persistent ECDSA P-256 certificate (keeps SKI fixed)</td>
                  </tr>
                  <tr>
                    <td className="mono">eebus-key.pem</td>
                    <td>Private key (0600 permissions)</td>
                  </tr>
                  <tr>
                    <td className="mono">eebus-trusted-peers.json</td>
                    <td>Saved paired EEBUS EMS peers</td>
                  </tr>
                  <tr>
                    <td className="mono">volvo_token.json</td>
                    <td>Latest rotated Volvo OAuth2 tokens (0600 permissions, read-only scope)</td>
                  </tr>
                  <tr>
                    <td className="mono">options.json</td>
                    <td>Home Assistant OS add-on options fallback</td>
                  </tr>
                </tbody>
              </table>
              <p className="guide-footnote">
                <strong>Security tip:</strong> Leave <code>volvo_refresh_token</code> and{' '}
                <code>volvo_access_token</code> blank in HA Configuration after signing in via OAuth2
                so tokens are not duplicated in <code>options.json</code>, and enable{' '}
                <strong>encrypted backups</strong> in Home Assistant to protect <code>/data</code>{' '}
                at rest.
              </p>
              <p className="guide-footnote">
                <strong>Networking note:</strong> Linux Docker (<code>network_mode: host</code>) and
                Home Assistant OS (<code>host_network: true</code>) support mDNS multicast for
                automatic EEBUS EMS discovery. Under Windows <code>wslc</code>, use{' '}
                <code>-p 0.0.0.0:8099:8099</code> to inspect the web UI; full mDNS pairing requires
                a host-networked Linux container or HAOS add-on.
              </p>
            </article>
          </section>
        </main>
      )}

      {selectedSession && (
        <div
          className="modal-backdrop"
          role="dialog"
          aria-modal="true"
          aria-label="Charging Session Details"
          onClick={() => setSelectedSession(null)}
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
                onClick={() => handleDeleteSession(selectedSession.id)}
              >
                {sessionDeleteBusy ? 'Deleting...' : 'Delete Session'}
              </button>
              <button
                type="button"
                className="btn btn-sm"
                onClick={() => setSelectedSession(null)}
              >
                Close
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
