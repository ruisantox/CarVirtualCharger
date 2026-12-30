import React, { useEffect, useMemo, useRef, useState } from 'react';
import Header from './components/Header.jsx';
import HeroFlowCard from './components/HeroFlowCard.jsx';
import LivePowerChart from './components/LivePowerChart.jsx';
import PhaseLoadCard from './components/PhaseLoadCard.jsx';
import BatterySocCard from './components/BatterySocCard.jsx';
import { WeeklyEnergyChart } from './components/EnergyCharts.jsx';
import CarAccountSetup from './components/CarAccountSetup.jsx';
import EebusPairingPanel from './components/EebusPairingPanel.jsx';
import LogConsole from './components/LogConsole.jsx';
import {
  RecentSessionsPanel,
  SessionDetailModal,
  SessionsPage,
} from './components/SessionsView.jsx';
import GuidePage from './components/GuidePage.jsx';
import {
  MAX_LOG_BUFFER,
  copyToClipboard,
  formatMonthLabel,
  isHomeSession,
} from './utils/formatters.js';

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
  const [phasesBusy, setPhasesBusy] = useState(false);
  const [phasesFeedback, setPhasesFeedback] = useState(null);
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
  const [activeTab, setActiveTab] = useState(() => {
    if (window.location.hash === '#guide') return 'guide';
    if (window.location.hash === '#sessions') return 'sessions';
    if (window.location.hash === '#logs') return 'logs';
    return 'dashboard';
  });
  const [liveSamples, setLiveSamples] = useState([]);

  const [logs, setLogs] = useState([]);
  const [sseConnected, setSseConnected] = useState(false);
  const [autoScroll, setAutoScroll] = useState(true);
  const [levelFilter, setLevelFilter] = useState('ALL');
  const [moduleFilter, setModuleFilter] = useState('ALL');
  const [searchQuery, setSearchQuery] = useState('');

  const logContainerRef = useRef(null);
  const seenIdsRef = useRef(new Set());

  const providerApiBase = selectedCarProvider === 'tesla' ? './api/tesla' : './api/volvo';
  const providerDisplayName = selectedCarProvider === 'tesla' ? 'Tesla' : 'Volvo';

  useEffect(() => {
    const syncTabFromHash = () => {
      if (window.location.hash === '#guide') setActiveTab('guide');
      else if (window.location.hash === '#sessions') setActiveTab('sessions');
      else if (window.location.hash === '#logs') setActiveTab('logs');
      else setActiveTab('dashboard');
    };
    window.addEventListener('hashchange', syncTabFromHash);
    return () => window.removeEventListener('hashchange', syncTabFromHash);
  }, []);

  const switchTab = (tab) => {
    setActiveTab(tab);
    const nextHash =
      tab === 'guide'
        ? '#guide'
        : tab === 'sessions'
          ? '#sessions'
          : tab === 'logs'
            ? '#logs'
            : '#dashboard';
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
          const t = data?.telemetry || {};
          const nextPowerW = Math.round(t.power_w || 0);
          const nextSoc = typeof t.soc_percent === 'number' ? t.soc_percent : null;
          const nowMs = Date.now();
          setLiveSamples((prev) => {
            const last = prev[prev.length - 1];
            const changed = !last || last.power_w !== nextPowerW || last.soc_percent !== nextSoc;
            const elapsed = last ? nowMs - new Date(last.ts).getTime() : Infinity;
            if (!changed && elapsed < 10000) return prev;
            const next = [
              ...prev,
              {
                ts: new Date(nowMs).toISOString(),
                power_w: nextPowerW,
                soc_percent: nextSoc,
              },
            ];
            return next.length > 60 ? next.slice(next.length - 60) : next;
          });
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
    const fetchOAuthStatus = async () => {
      try {
        const res = await fetch(`${providerApiBase}/oauth/status`, { cache: 'no-store' });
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
  }, [providerApiBase]);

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
    try {
      const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
      if (tz) params.set('tz', tz);
    } catch {
      // ignore unavailable Intl timezone
    }
    return `./api/sessions?${params.toString()}`;
  }, [sessionLocFilter, sessionYearFilter, sessionMonthFilter]);

  const handleSelectSession = (sess) => {
    setSessionActionError('');
    setSelectedSession(sess);
  };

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
        text: `Test Access Token saved! Polling ${providerDisplayName} API now — check Live Log Console (car ${selectedCarProvider}).`,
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
      await fetch(`${providerApiBase}/poll`, { method: 'POST' });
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
        text: `Login link ready. Open it, sign in with your ${providerDisplayName} account, then paste the redirected URL (or ?code=...) below.`,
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

  const victronControlEnabled = telemetry.victron_control_enabled === true;
  const activePhases = Array.isArray(eebus.active_phases) && eebus.active_phases.length > 0
    ? eebus.active_phases
    : ['a', 'b', 'c'];

  const handleTogglePhase = async (phaseKey) => {
    const exists = activePhases.includes(phaseKey);
    const next = exists
      ? activePhases.filter((p) => p !== phaseKey)
      : [...activePhases, phaseKey].sort();
    if (next.length === 0) {
      setPhasesFeedback({ ok: false, text: 'Keep at least one phase (L1, L2, or L3) selected.' });
      return;
    }
    setPhasesBusy(true);
    setPhasesFeedback(null);
    try {
      const res = await fetch('./api/eebus/phases', {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ phases: next }),
      });
      const payload = await res.json().catch(() => ({}));
      if (!res.ok) {
        throw new Error(payload.error || `HTTP ${res.status}`);
      }
      setStatus((prev) =>
        prev
          ? {
              ...prev,
              eebus: {
                ...(prev.eebus || {}),
                active_phases: payload.active_phases || next,
              },
              telemetry: payload.telemetry || prev.telemetry,
            }
          : prev
      );
      const labels = (payload.active_phases || next)
        .map((p) => (p === 'a' ? 'L1' : p === 'b' ? 'L2' : p === 'c' ? 'L3' : p))
        .join(', ');
      setPhasesFeedback({ ok: true, text: `Updated active phases: ${labels}` });
    } catch (err) {
      setPhasesFeedback({
        ok: false,
        text: err instanceof Error ? err.message : 'Failed to update phases',
      });
    } finally {
      setPhasesBusy(false);
    }
  };

  const pendingPeerCount = Array.isArray(eebus.pending_peers) ? eebus.pending_peers.length : 0;
  const isEebusExpanded = eebusOpen !== null ? eebusOpen : pendingPeerCount > 0;
  const isCarSetupExpanded =
    carSetupOpen !== null ? carSetupOpen : Boolean(oauthStatus && !oauthStatus.configured);

  return (
    <div className="app-shell">
      <Header
        service={service}
        eebus={eebus}
        oauthStatus={oauthStatus}
        phase1={phase1}
        providerDisplayName={providerDisplayName}
        activePhases={activePhases}
        pendingPeerCount={pendingPeerCount}
        isEebusExpanded={isEebusExpanded}
        isCarSetupExpanded={isCarSetupExpanded}
        activeTab={activeTab}
        sessionsCount={sessions.length}
        logsCount={logs.length}
        sseConnected={sseConnected}
        onToggleEebus={() => setEebusOpen(!isEebusExpanded)}
        onToggleCarSetup={() => setCarSetupOpen(!isCarSetupExpanded)}
        onSwitchTab={switchTab}
      />

      {isCarSetupExpanded && (
        <CarAccountSetup
          selectedCarProvider={selectedCarProvider}
          providerDisplayName={providerDisplayName}
          oauthStatus={oauthStatus}
          isCarSetupExpanded={isCarSetupExpanded}
          oauthRedirectUri={oauthRedirectUri}
          oauthAuthUrl={oauthAuthUrl}
          oauthCodeInput={oauthCodeInput}
          oauthBusy={oauthBusy}
          oauthFeedback={oauthFeedback}
          directTokenInput={directTokenInput}
          testTokenOpen={testTokenOpen}
          onToggleExpanded={() => setCarSetupOpen(false)}
          onCarProviderChange={handleCarProviderChange}
          onRedirectUriChange={setOauthRedirectUri}
          onCodeInputChange={setOauthCodeInput}
          onDirectTokenChange={setDirectTokenInput}
          onToggleTestToken={() => setTestTokenOpen((prev) => !prev)}
          onGenerateOAuthUrl={handleGenerateOAuthUrl}
          onExchangeOAuthCode={handleExchangeOAuthCode}
          onSaveDirectToken={handleSaveDirectToken}
          onClearToken={handleClearToken}
        />
      )}

      {isEebusExpanded && (
        <EebusPairingPanel
          eebus={eebus}
          telemetry={telemetry}
          deviceName={deviceName}
          brandName={brandName}
          modelName={modelName}
          deviceType={deviceType}
          pendingPeerCount={pendingPeerCount}
          isEebusExpanded={isEebusExpanded}
          copiedName={copiedName}
          copied={copied}
          pairingBusySki={pairingBusySki}
          pairFeedback={pairFeedback}
          activePhases={activePhases}
          phasesBusy={phasesBusy}
          phasesFeedback={phasesFeedback}
          onToggleExpanded={() => setEebusOpen(false)}
          onCopyDeviceName={handleCopyDeviceName}
          onCopySKI={handleCopySKI}
          onOpenGuide={() => switchTab('guide')}
          onPairService={handlePairService}
          onTogglePhase={handleTogglePhase}
        />
      )}

      {statusError && (
        <div className="banner-error" role="alert" id="api-error-banner">
          <span>API connection issue ({statusError}). Retrying every 2s...</span>
        </div>
      )}

      {activeTab === 'dashboard' ? (
        <main className="overview-stack" aria-label="Dashboard Overview">
          <HeroFlowCard
            telemetry={telemetry}
            eebus={eebus}
            phase2={phase2}
            providerDisplayName={providerDisplayName}
            activePhases={activePhases}
            victronControlEnabled={victronControlEnabled}
            chargeBusy={chargeBusy}
            chargeError={chargeError}
            victronCtrlBusy={victronCtrlBusy}
            victronCtrlError={victronCtrlError}
            pollBusy={pollBusy}
            onSetCharge={handleSetCharge}
            onToggleVictronControl={handleToggleVictronControl}
            onPollNow={handlePollNow}
          />

          <LivePowerChart
            telemetry={telemetry}
            sessions={sessions}
            liveSamples={liveSamples}
            providerDisplayName={providerDisplayName}
          />

          <div className="overview-two-col">
            <PhaseLoadCard
              telemetry={telemetry}
              activePhases={activePhases}
              phasesBusy={phasesBusy}
              phasesFeedback={phasesFeedback}
              onTogglePhase={handleTogglePhase}
            />
            <BatterySocCard
              telemetry={telemetry}
              phase2={phase2}
              providerDisplayName={providerDisplayName}
            />
          </div>

          <WeeklyEnergyChart sessions={sessions} />

          <RecentSessionsPanel
            sessions={sessions}
            onViewAll={() => switchTab('sessions')}
            onSelectSession={handleSelectSession}
          />
        </main>
      ) : activeTab === 'sessions' ? (
        <SessionsPage
          sessionLocFilter={sessionLocFilter}
          sessionYearFilter={sessionYearFilter}
          sessionMonthFilter={sessionMonthFilter}
          sessionYears={sessionYears}
          sessionSummary={sessionSummary}
          groupedSessions={groupedSessions}
          csvExportUrl={csvExportUrl}
          onLocFilterChange={setSessionLocFilter}
          onYearFilterChange={setSessionYearFilter}
          onMonthFilterChange={setSessionMonthFilter}
          onSelectSession={handleSelectSession}
        />
      ) : activeTab === 'logs' ? (
        <main className="overview-stack" aria-label="Event Logs">
          <LogConsole
            filteredLogs={filteredLogs}
            sseConnected={sseConnected}
            levelFilter={levelFilter}
            moduleFilter={moduleFilter}
            searchQuery={searchQuery}
            autoScroll={autoScroll}
            logContainerRef={logContainerRef}
            onLevelFilterChange={setLevelFilter}
            onModuleFilterChange={setModuleFilter}
            onSearchQueryChange={setSearchQuery}
            onToggleAutoScroll={() => setAutoScroll((prev) => !prev)}
            onClearLogs={() => setLogs([])}
          />
        </main>
      ) : (
        <GuidePage
          eebus={eebus}
          deviceName={deviceName}
          mdnsName={mdnsName}
          brandName={brandName}
          modelName={modelName}
          serialNumber={serialNumber}
          deviceType={deviceType}
          copiedName={copiedName}
          copied={copied}
          onCopyDeviceName={handleCopyDeviceName}
          onCopySKI={handleCopySKI}
        />
      )}

      <SessionDetailModal
        selectedSession={selectedSession}
        sessionActionError={sessionActionError}
        sessionDeleteBusy={sessionDeleteBusy}
        onDeleteSession={handleDeleteSession}
        onClose={() => setSelectedSession(null)}
      />
    </div>
  );
}
