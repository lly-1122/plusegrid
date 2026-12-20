import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { api } from './api/client';
import { AddHostModal } from './components/AddHostModal';
import { ExportReportModal } from './components/ExportReportModal';
import { Layout, type NavTab } from './components/Layout';
import { MonitorFormModal } from './components/MonitorFormModal';
import { useI18n } from './i18n';
import { HostDetailPage } from './pages/HostDetailPage';
import { HostsPage } from './pages/HostsPage';
import { IncidentDetailPage } from './pages/IncidentDetailPage';
import { IncidentsPage } from './pages/IncidentsPage';
import { LoginPage } from './pages/LoginPage';
import { MonitorDetailPage } from './pages/MonitorDetailPage';
import { MonitorsPage } from './pages/MonitorsPage';
import { NetworkPage } from './pages/NetworkPage';
import { RoadmapPage } from './pages/RoadmapPage';
import type {
  AuthMeResponse,
  FleetSummary,
  HostOverview,
  Incident,
  IncidentSummary,
  MonitorListItem,
  MonitorsSummary,
  Silence,
} from './types/monitor';

const EMPTY_SUMMARY: FleetSummary = {
  total: 0,
  online: 0,
  offline: 0,
  pending: 0,
  healthy: 0,
  warning: 0,
  containers_total: 0,
  containers_running: 0,
  avg_cpu: 0,
  avg_mem: 0,
};

const EMPTY_MONITORS_SUMMARY: MonitorsSummary = {
  total: 0,
  up: 0,
  degraded: 0,
  down: 0,
  paused: 0,
  pending: 0,
  expiring_certs: 0,
  avg_latency_ms: 0,
  uptime_24h: 0,
};

const EMPTY_INCIDENT_SUMMARY: IncidentSummary = {
  open: 0,
  acknowledged: 0,
  active_total: 0,
  critical: 0,
  warning: 0,
  triggered_24h: 0,
  avg_mttr_24h_sec: 0,
};

function isNetworkDevice(h: HostOverview): boolean {
  return h.config.source_type === 'prometheus';
}

function computeServerSummary(list: HostOverview[]): FleetSummary {
  const s: FleetSummary = { ...EMPTY_SUMMARY, total: list.length };
  let cpuSum = 0;
  let memSum = 0;
  let metricCount = 0;
  for (const h of list) {
    if (h.status === 'online') s.online++;
    else if (h.status === 'pending') s.pending++;
    else s.offline++;
    if (h.health === 'healthy') s.healthy++;
    else if (h.health === 'warning') s.warning++;
    s.containers_total += h.containers_total;
    s.containers_running += h.containers_running;
    if (h.status === 'online' && h.latest) {
      cpuSum += h.latest.cpu_pct;
      memSum += h.latest.mem_pct;
      metricCount++;
    }
  }
  if (metricCount > 0) {
    s.avg_cpu = cpuSum / metricCount;
    s.avg_mem = memSum / metricCount;
  }
  return s;
}

function parseRouteFromPath(): {
  tab: NavTab;
  hostId: string | null;
  monitorId: string | null;
  incidentId: string | null;
} {
  const path = window.location.pathname;
  const netMatch = path.match(/^\/network\/([^/]+)$/);
  if (netMatch) {
    return { tab: 'network', hostId: decodeURIComponent(netMatch[1]), monitorId: null, incidentId: null };
  }
  const hostMatch = path.match(/^\/hosts\/([^/]+)$/);
  if (hostMatch) {
    return { tab: 'hosts', hostId: decodeURIComponent(hostMatch[1]), monitorId: null, incidentId: null };
  }
  const monMatch = path.match(/^\/monitors\/([^/]+)$/);
  if (monMatch) {
    return { tab: 'monitors', hostId: null, monitorId: decodeURIComponent(monMatch[1]), incidentId: null };
  }
  const incMatch = path.match(/^\/incidents\/([^/]+)$/);
  if (incMatch) {
    return { tab: 'incidents', hostId: null, monitorId: null, incidentId: decodeURIComponent(incMatch[1]) };
  }
  if (path === '/network') return { tab: 'network', hostId: null, monitorId: null, incidentId: null };
  if (path === '/monitors') return { tab: 'monitors', hostId: null, monitorId: null, incidentId: null };
  if (path === '/logs') return { tab: 'logs', hostId: null, monitorId: null, incidentId: null };
  if (path === '/incidents') return { tab: 'incidents', hostId: null, monitorId: null, incidentId: null };
  return { tab: 'hosts', hostId: null, monitorId: null, incidentId: null };
}

export function App() {
  const { t } = useI18n();
  const [theme, setTheme] = useState<'dark' | 'light'>(() => {
    const saved = localStorage.getItem('pg_theme');
    return saved === 'light' ? 'light' : 'dark';
  });

  const [auth, setAuth] = useState<AuthMeResponse | null>(null);
  const [authChecked, setAuthChecked] = useState(false);

  const initialRoute = parseRouteFromPath();
  const [activeTab, setActiveTab] = useState<NavTab>(initialRoute.tab);
  const [selectedHostId, setSelectedHostId] = useState<string | null>(initialRoute.hostId);
  const [selectedMonitorId, setSelectedMonitorId] = useState<string | null>(initialRoute.monitorId);
  const [selectedIncidentId, setSelectedIncidentId] = useState<string | null>(initialRoute.incidentId);

  const [hosts, setHosts] = useState<HostOverview[]>([]);
  const [hostsLoading, setHostsLoading] = useState(true);
  const [showAddHost, setShowAddHost] = useState(false);
  const [addHostMode, setAddHostMode] = useState<'agent' | 'prometheus'>('agent');
  const [showExportReport, setShowExportReport] = useState(false);

  const [monitorSummary, setMonitorSummary] = useState<MonitorsSummary>(EMPTY_MONITORS_SUMMARY);
  const [monitors, setMonitors] = useState<MonitorListItem[]>([]);
  const [monitorsLoading, setMonitorsLoading] = useState(true);
  const [defaultProxyConfigured, setDefaultProxyConfigured] = useState(false);
  const [defaultProxyDisplay, setDefaultProxyDisplay] = useState('');
  const [showAddMonitor, setShowAddMonitor] = useState(false);

  // Active incidents & active silences power sidebar badge + bi-directional Host/Monitor alerts & 1-click mute
  const [incidentSummary, setIncidentSummary] = useState<IncidentSummary>(EMPTY_INCIDENT_SUMMARY);
  const [activeIncidents, setActiveIncidents] = useState<Incident[]>([]);
  const [activeSilences, setActiveSilences] = useState<Silence[]>([]);

  const [sseConnected, setSseConnected] = useState(false);
  const [liveTick, setLiveTick] = useState(0);
  const [monitorLiveTick, setMonitorLiveTick] = useState(0);
  const [incidentLiveTick, setIncidentLiveTick] = useState(0);

  const hostDebounceRef = useRef<number | null>(null);
  const monitorDebounceRef = useRef<number | null>(null);
  const incidentDebounceRef = useRef<number | null>(null);
  const activeTabRef = useRef<NavTab>(activeTab);
  const selectedMonitorIdRef = useRef<string | null>(selectedMonitorId);

  useEffect(() => {
    activeTabRef.current = activeTab;
  }, [activeTab]);

  useEffect(() => {
    selectedMonitorIdRef.current = selectedMonitorId;
  }, [selectedMonitorId]);

  useEffect(() => {
    document.documentElement.classList.toggle('dark', theme === 'dark');
    localStorage.setItem('pg_theme', theme);
  }, [theme]);

  useEffect(() => {
    const onPop = () => {
      const r = parseRouteFromPath();
      setActiveTab(r.tab);
      setSelectedHostId(r.hostId);
      setSelectedMonitorId(r.monitorId);
      setSelectedIncidentId(r.incidentId);
    };
    window.addEventListener('popstate', onPop);
    return () => window.removeEventListener('popstate', onPop);
  }, []);

  const checkSession = useCallback(async () => {
    try {
      const me = await api.me();
      setAuth(me);
    } catch {
      setAuth(null);
    } finally {
      setAuthChecked(true);
    }
  }, []);

  useEffect(() => {
    checkSession();
  }, [checkSession]);

  const fetchHosts = useCallback(async () => {
    try {
      const res = await api.listHosts();
      setHosts(res.hosts ?? []);
    } catch {
      // ignore transient poll errors
    } finally {
      setHostsLoading(false);
    }
  }, []);

  const serverHosts = useMemo(() => hosts.filter((h) => !isNetworkDevice(h)), [hosts]);
  const networkDevices = useMemo(() => hosts.filter((h) => isNetworkDevice(h)), [hosts]);
  const serverSummary = useMemo(() => computeServerSummary(serverHosts), [serverHosts]);

  const fetchMonitors = useCallback(async () => {
    try {
      const res = await api.listMonitors();
      setMonitorSummary(res.summary);
      setMonitors(res.monitors ?? []);
      setDefaultProxyConfigured(Boolean(res.default_proxy_configured));
      setDefaultProxyDisplay(res.default_proxy_display || '');
    } catch {
      // ignore transient poll errors
    } finally {
      setMonitorsLoading(false);
    }
  }, []);

  const fetchActiveAlerts = useCallback(async () => {
    try {
      const [incRes, silRes] = await Promise.all([
        api.listIncidents({ status: 'active', limit: 100 }),
        api.listSilences(true),
      ]);
      setIncidentSummary(incRes.summary);
      setActiveIncidents(incRes.incidents ?? []);
      setActiveSilences(silRes.silences ?? []);
    } catch {
      // ignore transient poll errors
    }
  }, []);

  useEffect(() => {
    if (!auth) return;
    fetchHosts();
    fetchActiveAlerts();
    const hostTimer = window.setInterval(fetchHosts, 15000);
    const alertTimer = window.setInterval(fetchActiveAlerts, 30000);
    return () => {
      window.clearInterval(hostTimer);
      window.clearInterval(alertTimer);
    };
  }, [auth, fetchHosts, fetchActiveAlerts]);

  useEffect(() => {
    if (!auth || activeTab !== 'monitors') return;
    fetchMonitors();
    const timer = window.setInterval(fetchMonitors, 30000);
    return () => window.clearInterval(timer);
  }, [auth, activeTab, fetchMonitors]);

  // Real-time SSE updates (debounced to keep single-connection SQLite load minimal)
  useEffect(() => {
    if (!auth) return;
    const es = new EventSource('/api/v1/events', { withCredentials: true });
    es.onopen = () => setSseConnected(true);
    es.onerror = () => setSseConnected(false);

    es.addEventListener('host_update', () => {
      if (hostDebounceRef.current) window.clearTimeout(hostDebounceRef.current);
      hostDebounceRef.current = window.setTimeout(() => {
        fetchHosts();
        setLiveTick((n) => n + 1);
      }, 350);
    });

    es.addEventListener('monitor_update', (evt) => {
      if (activeTabRef.current !== 'monitors') return;
      let eventMonitorId = '';
      try {
        const parsed = JSON.parse((evt as MessageEvent).data || '{}');
        if (typeof parsed.monitor_id === 'string') {
          eventMonitorId = parsed.monitor_id;
        }
      } catch {
        // ignore malformed payload
      }

      const curDetailId = selectedMonitorIdRef.current;
      if (curDetailId && eventMonitorId && eventMonitorId !== curDetailId) {
        return;
      }

      if (monitorDebounceRef.current) window.clearTimeout(monitorDebounceRef.current);
      monitorDebounceRef.current = window.setTimeout(() => {
        if (selectedMonitorIdRef.current) {
          setMonitorLiveTick((n) => n + 1);
        } else if (activeTabRef.current === 'monitors') {
          fetchMonitors();
        }
      }, 1200);
    });

    es.addEventListener('incident_update', () => {
      if (incidentDebounceRef.current) window.clearTimeout(incidentDebounceRef.current);
      incidentDebounceRef.current = window.setTimeout(() => {
        fetchActiveAlerts();
        setIncidentLiveTick((n) => n + 1);
      }, 1000);
    });

    return () => {
      if (hostDebounceRef.current) window.clearTimeout(hostDebounceRef.current);
      if (monitorDebounceRef.current) window.clearTimeout(monitorDebounceRef.current);
      if (incidentDebounceRef.current) window.clearTimeout(incidentDebounceRef.current);
      es.close();
      setSseConnected(false);
    };
  }, [auth, fetchHosts, fetchMonitors, fetchActiveAlerts]);

  const navigateTab = (tab: NavTab) => {
    setActiveTab(tab);
    setSelectedHostId(null);
    setSelectedMonitorId(null);
    setSelectedIncidentId(null);
    const nextPath = tab === 'hosts' ? '/' : `/${tab}`;
    if (window.location.pathname !== nextPath) {
      window.history.pushState(null, '', nextPath);
    }
  };

  const openAddHost = (mode: 'agent' | 'prometheus') => {
    setAddHostMode(mode);
    setShowAddHost(true);
  };

  const navigateNetworkDevice = (id: string) => {
    setActiveTab('network');
    setSelectedHostId(id);
    setSelectedMonitorId(null);
    setSelectedIncidentId(null);
    window.history.pushState(null, '', `/network/${encodeURIComponent(id)}`);
  };

  const navigateHost = (id: string) => {
    const target = hosts.find((h) => h.id === id);
    if (target && isNetworkDevice(target)) {
      navigateNetworkDevice(id);
      return;
    }
    setActiveTab('hosts');
    setSelectedHostId(id);
    setSelectedMonitorId(null);
    setSelectedIncidentId(null);
    window.history.pushState(null, '', `/hosts/${encodeURIComponent(id)}`);
  };

  const navigateMonitor = (id: string) => {
    setActiveTab('monitors');
    setSelectedHostId(null);
    setSelectedMonitorId(id);
    setSelectedIncidentId(null);
    window.history.pushState(null, '', `/monitors/${encodeURIComponent(id)}`);
  };

  const navigateIncident = (id: string) => {
    setActiveTab('incidents');
    setSelectedHostId(null);
    setSelectedMonitorId(null);
    setSelectedIncidentId(id);
    window.history.pushState(null, '', `/incidents/${encodeURIComponent(id)}`);
  };

  const handleLogout = async () => {
    try {
      await api.logout();
    } finally {
      setAuth(null);
      setHosts([]);
      setMonitors([]);
      setMonitorSummary(EMPTY_MONITORS_SUMMARY);
      setActiveIncidents([]);
      setActiveSilences([]);
      setIncidentSummary(EMPTY_INCIDENT_SUMMARY);
    }
  };

  if (!authChecked) {
    return (
      <div className="min-h-screen flex items-center justify-center bg-[var(--pg-canvas)] text-xs text-[var(--pg-text-muted)]">
        {t('app.connecting')}
      </div>
    );
  }

  if (!auth) {
    return (
      <LoginPage
        theme={theme}
        onToggleTheme={() => setTheme((t) => (t === 'dark' ? 'light' : 'dark'))}
        onSuccess={checkSession}
      />
    );
  }

  const isMonitorsTab = activeTab === 'monitors';
  const isNetworkTab = activeTab === 'network';

  const selectedHostObj = selectedHostId ? hosts.find((h) => h.id === selectedHostId) : undefined;
  const detailBackTab: NavTab =
    selectedHostObj && isNetworkDevice(selectedHostObj)
      ? 'network'
      : activeTab === 'network'
        ? 'network'
        : 'hosts';

  const primaryActionLabel = isMonitorsTab
    ? t('layout.addMonitor')
    : isNetworkTab
      ? t('layout.addNetwork')
      : t('layout.addHost');

  const handlePrimaryAction = () => {
    if (isMonitorsTab) {
      setShowAddMonitor(true);
    } else if (isNetworkTab) {
      openAddHost('prometheus');
    } else {
      openAddHost('agent');
    }
  };

  const pageHero =
    selectedHostId || selectedMonitorId || selectedIncidentId
      ? null
      : activeTab === 'hosts'
        ? { title: t('nav.hosts'), subtitle: t('page.sub.hosts') }
        : activeTab === 'network'
          ? { title: t('nav.network'), subtitle: t('page.sub.network') }
          : activeTab === 'monitors'
            ? { title: t('nav.monitors'), subtitle: t('page.sub.monitors') }
            : activeTab === 'incidents'
              ? { title: t('nav.incidents'), subtitle: t('page.sub.incidents') }
              : { title: t('nav.logs'), subtitle: t('page.sub.logs') };

  return (
    <Layout
      user={auth.user}
      version={auth.version}
      activeTab={activeTab}
      onSelectTab={navigateTab}
      activeIncidentsCount={incidentSummary.active_total}
      criticalIncidentsCount={incidentSummary.critical}
      theme={theme}
      onToggleTheme={() => setTheme((t) => (t === 'dark' ? 'light' : 'dark'))}
      sseConnected={sseConnected}
      onExportReport={() => setShowExportReport(true)}
      primaryActionLabel={primaryActionLabel}
      onPrimaryAction={handlePrimaryAction}
      onLogout={handleLogout}
      hero={pageHero}
    >
      {activeTab === 'hosts' || activeTab === 'network' ? (
        selectedHostId ? (
          <HostDetailPage
            hostId={selectedHostId}
            liveTick={liveTick}
            activeIncidents={activeIncidents}
            activeSilences={activeSilences}
            onBack={() => navigateTab(detailBackTab)}
            onSelectIncident={navigateIncident}
            onHostChanged={fetchHosts}
            onAlertsChanged={fetchActiveAlerts}
          />
        ) : activeTab === 'network' ? (
          <NetworkPage
            devices={networkDevices}
            activeIncidents={activeIncidents}
            loading={hostsLoading}
            onSelectDevice={navigateNetworkDevice}
            onSelectIncident={navigateIncident}
            onAddDevice={() => openAddHost('prometheus')}
          />
        ) : (
          <HostsPage
            summary={serverSummary}
            hosts={serverHosts}
            activeIncidents={activeIncidents}
            loading={hostsLoading}
            onSelectHost={navigateHost}
            onSelectIncident={navigateIncident}
            onAddHost={() => openAddHost('agent')}
          />
        )
      ) : activeTab === 'monitors' ? (
        selectedMonitorId ? (
          <MonitorDetailPage
            monitorId={selectedMonitorId}
            liveTick={monitorLiveTick}
            activeIncidents={activeIncidents}
            activeSilences={activeSilences}
            onBack={() => navigateTab('monitors')}
            onSelectIncident={navigateIncident}
            onChanged={fetchMonitors}
            onAlertsChanged={fetchActiveAlerts}
          />
        ) : (
          <MonitorsPage
            summary={monitorSummary}
            monitors={monitors}
            activeIncidents={activeIncidents}
            loading={monitorsLoading}
            onSelectMonitor={navigateMonitor}
            onSelectIncident={navigateIncident}
            onAddMonitor={() => setShowAddMonitor(true)}
            onRefresh={fetchMonitors}
          />
        )
      ) : activeTab === 'incidents' ? (
        selectedIncidentId ? (
          <IncidentDetailPage
            incidentId={selectedIncidentId}
            liveTick={incidentLiveTick}
            activeSilences={activeSilences}
            onBack={() => navigateTab('incidents')}
            onSelectHost={navigateHost}
            onSelectMonitor={navigateMonitor}
            onChanged={fetchActiveAlerts}
          />
        ) : (
          <IncidentsPage
            liveTick={incidentLiveTick}
            onSelectIncident={navigateIncident}
            onSelectHost={navigateHost}
            onSelectMonitor={navigateMonitor}
            onChanged={fetchActiveAlerts}
          />
        )
      ) : (
        <RoadmapPage tab={activeTab} />
      )}

      {showAddHost && (
        <AddHostModal
          defaultMode={addHostMode}
          onClose={() => setShowAddHost(false)}
          onCreated={fetchHosts}
        />
      )}

      {showAddMonitor && (
        <MonitorFormModal
          defaultProxyConfigured={defaultProxyConfigured}
          defaultProxyDisplay={defaultProxyDisplay}
          onClose={() => setShowAddMonitor(false)}
          onSaved={fetchMonitors}
        />
      )}

      {showExportReport && (
        <ExportReportModal
          hosts={hosts}
          defaultScope="all"
          onClose={() => setShowExportReport(false)}
        />
      )}
    </Layout>
  );
}
export default App;
