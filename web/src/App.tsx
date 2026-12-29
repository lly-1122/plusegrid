import { Suspense, lazy, useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { api } from './api/client';
import { Layout, type BreadcrumbItem, type NavTab } from './components/Layout';
import { useI18n } from './i18n';
import { LoginPage, type MotionMode } from './pages/LoginPage';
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
import { isNetworkDeviceHost } from './utils/hostKind';

const OverviewPage = lazy(() =>
  import('./pages/OverviewPage').then((m) => ({ default: m.OverviewPage })),
);
const HostsPage = lazy(() =>
  import('./pages/HostsPage').then((m) => ({ default: m.HostsPage })),
);
const HostDetailPage = lazy(() =>
  import('./pages/HostDetailPage').then((m) => ({ default: m.HostDetailPage })),
);
const NetworkPage = lazy(() =>
  import('./pages/NetworkPage').then((m) => ({ default: m.NetworkPage })),
);
const MonitorsPage = lazy(() =>
  import('./pages/MonitorsPage').then((m) => ({ default: m.MonitorsPage })),
);
const MonitorDetailPage = lazy(() =>
  import('./pages/MonitorDetailPage').then((m) => ({ default: m.MonitorDetailPage })),
);
const IncidentsPage = lazy(() =>
  import('./pages/IncidentsPage').then((m) => ({ default: m.IncidentsPage })),
);
const IncidentDetailPage = lazy(() =>
  import('./pages/IncidentDetailPage').then((m) => ({ default: m.IncidentDetailPage })),
);
const RoadmapPage = lazy(() =>
  import('./pages/RoadmapPage').then((m) => ({ default: m.RoadmapPage })),
);
const CommandPalette = lazy(() =>
  import('./components/CommandPalette').then((m) => ({ default: m.CommandPalette })),
);
const AddHostModal = lazy(() =>
  import('./components/AddHostModal').then((m) => ({ default: m.AddHostModal })),
);
const MonitorFormModal = lazy(() =>
  import('./components/MonitorFormModal').then((m) => ({ default: m.MonitorFormModal })),
);
const ExportReportModal = lazy(() =>
  import('./components/ExportReportModal').then((m) => ({ default: m.ExportReportModal })),
);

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
  return isNetworkDeviceHost(h);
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
  if (path === '/hosts') return { tab: 'hosts', hostId: null, monitorId: null, incidentId: null };
  if (path === '/network') return { tab: 'network', hostId: null, monitorId: null, incidentId: null };
  if (path === '/monitors') return { tab: 'monitors', hostId: null, monitorId: null, incidentId: null };
  if (path === '/logs') return { tab: 'logs', hostId: null, monitorId: null, incidentId: null };
  if (path === '/incidents') return { tab: 'incidents', hostId: null, monitorId: null, incidentId: null };
  return { tab: 'overview', hostId: null, monitorId: null, incidentId: null };
}

export function App() {
  const { t } = useI18n();
  const [theme, setTheme] = useState<'dark' | 'light'>(() => {
    const saved = localStorage.getItem('pg_theme_v2');
    return saved === 'dark' ? 'dark' : 'light';
  });
  const [motionMode, setMotionMode] = useState<MotionMode>(() => {
    const saved = localStorage.getItem('pg_motion');
    return saved === 'login' || saved === 'off' ? saved : 'full';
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
  const [addHostMode, setAddHostMode] = useState<'agent' | 'agent_pull' | 'prometheus'>('agent');
  const [addHostPromKind, setAddHostPromKind] = useState<'' | 'auto' | 'node' | 'router' | 'app'>('auto');
  const [showExportReport, setShowExportReport] = useState(false);
  const [showCommandPalette, setShowCommandPalette] = useState(false);

  const [monitorSummary, setMonitorSummary] = useState<MonitorsSummary>(EMPTY_MONITORS_SUMMARY);
  const [monitors, setMonitors] = useState<MonitorListItem[]>([]);
  const [monitorsLoading, setMonitorsLoading] = useState(true);
  const [defaultProxyConfigured, setDefaultProxyConfigured] = useState(false);
  const [defaultProxyDisplay, setDefaultProxyDisplay] = useState('');
  const [showAddMonitor, setShowAddMonitor] = useState(false);

  const [incidentSummary, setIncidentSummary] = useState<IncidentSummary>(EMPTY_INCIDENT_SUMMARY);
  const [activeIncidents, setActiveIncidents] = useState<Incident[]>([]);
  const [activeSilences, setActiveSilences] = useState<Silence[]>([]);

  const [sseConnected, setSseConnected] = useState(false);
  const [lastSyncedAt, setLastSyncedAt] = useState<number | null>(null);
  const [syncing, setSyncing] = useState(false);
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
    localStorage.setItem('pg_theme_v2', theme);
  }, [theme]);

  useEffect(() => {
    localStorage.setItem('pg_motion', motionMode);
  }, [motionMode]);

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
      setLastSyncedAt(Math.floor(Date.now() / 1000));
    } catch {
      // ignore transient poll errors
    } finally {
      setHostsLoading(false);
    }
  }, []);

  const serverHosts = useMemo(() => hosts.filter((h) => !isNetworkDevice(h)), [hosts]);
  const networkDevices = useMemo(() => hosts.filter((h) => isNetworkDevice(h)), [hosts]);
  const networkDeviceIds = useMemo(() => new Set(networkDevices.map((d) => d.id)), [networkDevices]);
  const serverSummary = useMemo(() => computeServerSummary(serverHosts), [serverHosts]);

  const fetchMonitors = useCallback(async () => {
    try {
      const res = await api.listMonitors();
      setMonitorSummary(res.summary);
      setMonitors(res.monitors ?? []);
      setDefaultProxyConfigured(Boolean(res.default_proxy_configured));
      setDefaultProxyDisplay(res.default_proxy_display || '');
      setLastSyncedAt(Math.floor(Date.now() / 1000));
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
      setLastSyncedAt(Math.floor(Date.now() / 1000));
    } catch {
      // ignore transient poll errors
    }
  }, []);

  const handleForceSync = useCallback(async () => {
    setSyncing(true);
    try {
      await Promise.all([fetchHosts(), fetchMonitors(), fetchActiveAlerts()]);
    } finally {
      setSyncing(false);
    }
  }, [fetchHosts, fetchMonitors, fetchActiveAlerts]);

  useEffect(() => {
    if (!auth) return;
    fetchHosts();
    fetchMonitors();
    fetchActiveAlerts();
    const hostTimer = window.setInterval(fetchHosts, 15000);
    const monTimer = window.setInterval(fetchMonitors, 30000);
    const alertTimer = window.setInterval(fetchActiveAlerts, 30000);
    return () => {
      window.clearInterval(hostTimer);
      window.clearInterval(monTimer);
      window.clearInterval(alertTimer);
    };
  }, [auth, fetchHosts, fetchMonitors, fetchActiveAlerts]);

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
      if (activeTabRef.current !== 'monitors' && activeTabRef.current !== 'overview') return;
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
        } else {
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
    const nextPath = tab === 'overview' ? '/' : `/${tab}`;
    if (window.location.pathname !== nextPath) {
      window.history.pushState(null, '', nextPath);
    }
  };

  const openAddHost = (
    mode: 'agent' | 'agent_pull' | 'prometheus',
    promKind: '' | 'auto' | 'node' | 'router' | 'app' = mode === 'prometheus' ? 'router' : 'auto',
  ) => {
    setAddHostMode(mode);
    setAddHostPromKind(promKind);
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
      setLastSyncedAt(null);
    }
  };

  const navCounts = useMemo(() => {
    const hostProblems = serverHosts.filter((h) => h.status === 'offline' || h.health === 'warning').length;
    const hostCritical = serverHosts.some((h) => h.status === 'offline');
    const netProblems = networkDevices.filter(
      (d) => d.status === 'offline' || d.health === 'warning' || (d.router?.has_campus_guards && !d.router.guards_ok),
    ).length;
    const netCritical = networkDevices.some((d) => d.status === 'offline');
    const monProblems = monitorSummary.down + monitorSummary.degraded;
    const monCritical = monitorSummary.down > 0;
    return {
      hosts: { total: serverHosts.length, problem: hostProblems, critical: hostCritical },
      network: { total: networkDevices.length, problem: netProblems, critical: netCritical },
      monitors: { total: monitorSummary.total, problem: monProblems, critical: monCritical },
    };
  }, [serverHosts, networkDevices, monitorSummary]);

  const selectedHostObj = selectedHostId ? hosts.find((h) => h.id === selectedHostId) : undefined;
  const selectedMonitorObj = selectedMonitorId ? monitors.find((m) => m.id === selectedMonitorId) : undefined;

  const currentPageLabel = useMemo(() => {
    if (activeTab === 'hosts') {
      return selectedHostId ? selectedHostObj?.name || selectedHostId : t('nav.hosts');
    }
    if (activeTab === 'network') {
      return selectedHostId ? selectedHostObj?.name || selectedHostId : t('nav.network');
    }
    if (activeTab === 'monitors') {
      return selectedMonitorId ? selectedMonitorObj?.name || selectedMonitorId : t('nav.monitors');
    }
    if (activeTab === 'incidents') {
      return selectedIncidentId ? `#${selectedIncidentId.slice(0, 8)}` : t('nav.incidents');
    }
    if (activeTab === 'logs') {
      return t('nav.logs');
    }
    return t('nav.overview');
  }, [
    activeTab,
    selectedHostId,
    selectedHostObj?.name,
    selectedMonitorId,
    selectedMonitorObj?.name,
    selectedIncidentId,
    t,
  ]);

  const urgentAlertCount = useMemo(() => {
    if (incidentSummary.active_total > 0) return incidentSummary.active_total;
    const netOffline = networkDevices.filter((d) => d.status === 'offline').length;
    return serverSummary.offline + netOffline + monitorSummary.down;
  }, [incidentSummary.active_total, serverSummary.offline, networkDevices, monitorSummary.down]);

  useEffect(() => {
    if (!auth) {
      document.title = 'PulseGrid';
      return;
    }
    const prefix = urgentAlertCount > 0 ? `(${urgentAlertCount}) ` : '';
    document.title = `${prefix}${currentPageLabel} · PulseGrid`;
  }, [auth, urgentAlertCount, currentPageLabel]);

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
        onToggleTheme={() => setTheme((prev) => (prev === 'dark' ? 'light' : 'dark'))}
        motionMode={motionMode}
        onSuccess={checkSession}
      />
    );
  }

  const detailBackTab: NavTab =
    selectedHostObj && isNetworkDevice(selectedHostObj)
      ? 'network'
      : activeTab === 'network'
        ? 'network'
        : 'hosts';

  const breadcrumbs: BreadcrumbItem[] = (() => {
    if (activeTab === 'overview') {
      return [{ label: t('nav.overview') }];
    }
    const root: BreadcrumbItem = { label: t('nav.overview'), onClick: () => navigateTab('overview') };
    if (activeTab === 'hosts') {
      if (selectedHostId) {
        return [
          root,
          { label: t('nav.hosts'), onClick: () => navigateTab('hosts') },
          { label: selectedHostObj?.name || selectedHostId },
        ];
      }
      return [root, { label: t('nav.hosts') }];
    }
    if (activeTab === 'network') {
      if (selectedHostId) {
        return [
          root,
          { label: t('nav.network'), onClick: () => navigateTab('network') },
          { label: selectedHostObj?.name || selectedHostId },
        ];
      }
      return [root, { label: t('nav.network') }];
    }
    if (activeTab === 'monitors') {
      if (selectedMonitorId) {
        return [
          root,
          { label: t('nav.monitors'), onClick: () => navigateTab('monitors') },
          { label: selectedMonitorObj?.name || selectedMonitorId },
        ];
      }
      return [root, { label: t('nav.monitors') }];
    }
    if (activeTab === 'incidents') {
      if (selectedIncidentId) {
        return [
          root,
          { label: t('nav.incidents'), onClick: () => navigateTab('incidents') },
          { label: `#${selectedIncidentId.slice(0, 8)}` },
        ];
      }
      return [root, { label: t('nav.incidents') }];
    }
    return [root, { label: t('nav.logs') }];
  })();

  const routeTransitionKey = `${activeTab}:${selectedHostId || ''}:${selectedMonitorId || ''}:${selectedIncidentId || ''}`;

  return (
    <Layout
      user={auth.user}
      version={auth.version}
      activeTab={activeTab}
      onSelectTab={navigateTab}
      showLogsTab={Boolean(auth.features?.vlogs_enabled)}
      navCounts={navCounts}
      activeIncidentsCount={incidentSummary.active_total}
      criticalIncidentsCount={incidentSummary.critical}
      theme={theme}
      onToggleTheme={() => setTheme((prev) => (prev === 'dark' ? 'light' : 'dark'))}
      motionMode={motionMode}
      onChangeMotionMode={setMotionMode}
      routeTransitionKey={routeTransitionKey}
      sseConnected={sseConnected}
      lastSyncedAt={lastSyncedAt}
      syncing={syncing}
      onForceSync={handleForceSync}
      breadcrumbs={breadcrumbs}
      onExportReport={() => setShowExportReport(true)}
      onOpenCommandPalette={() => setShowCommandPalette(true)}
      onLogout={handleLogout}
    >
      <Suspense
        fallback={
          <div className="py-16 text-center text-xs text-[var(--pg-text-muted)]">
            {t('app.connecting')}
          </div>
        }
      >
        {activeTab === 'overview' ? (
          <OverviewPage
            serverHosts={serverHosts}
            networkDevices={networkDevices}
            serverSummary={serverSummary}
            monitors={monitors}
            monitorSummary={monitorSummary}
            incidentSummary={incidentSummary}
            activeIncidents={activeIncidents}
            networkDeviceIds={networkDeviceIds}
            incidentLiveTick={incidentLiveTick}
            loading={hostsLoading}
            onSelectHost={navigateHost}
            onSelectNetwork={navigateNetworkDevice}
            onSelectMonitor={navigateMonitor}
            onSelectIncident={navigateIncident}
            onNavigateTab={navigateTab}
            onAddHost={() => openAddHost('agent')}
            onAddDevice={() => openAddHost('prometheus')}
            onAddMonitor={() => setShowAddMonitor(true)}
          />
        ) : activeTab === 'hosts' || activeTab === 'network' ? (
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
              onChanged={fetchHosts}
              onAlertsChanged={fetchActiveAlerts}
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
              onChanged={fetchHosts}
              onAlertsChanged={fetchActiveAlerts}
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
              onAlertsChanged={fetchActiveAlerts}
            />
          )
        ) : activeTab === 'incidents' ? (
          selectedIncidentId ? (
            <IncidentDetailPage
              incidentId={selectedIncidentId}
              liveTick={incidentLiveTick}
              activeSilences={activeSilences}
              networkDeviceIds={networkDeviceIds}
              onBack={() => navigateTab('incidents')}
              onSelectHost={navigateHost}
              onSelectMonitor={navigateMonitor}
              onChanged={fetchActiveAlerts}
            />
          ) : (
            <IncidentsPage
              liveTick={incidentLiveTick}
              networkDeviceIds={networkDeviceIds}
              onSelectIncident={navigateIncident}
              onSelectHost={navigateHost}
              onSelectMonitor={navigateMonitor}
              onChanged={fetchActiveAlerts}
            />
          )
        ) : (
          <RoadmapPage tab={activeTab} />
        )}
      </Suspense>

      <Suspense fallback={null}>
        {showCommandPalette && (
          <CommandPalette
            open={showCommandPalette}
            onClose={() => setShowCommandPalette(false)}
            serverHosts={serverHosts}
            networkDevices={networkDevices}
            monitors={monitors}
            activeIncidents={activeIncidents}
            networkDeviceIds={networkDeviceIds}
            onSelectTab={navigateTab}
            onSelectHost={navigateHost}
            onSelectNetwork={navigateNetworkDevice}
            onSelectMonitor={navigateMonitor}
            onSelectIncident={navigateIncident}
          />
        )}

        {showAddHost && (
          <AddHostModal
            defaultMode={addHostMode}
            defaultPromKind={addHostPromKind}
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
      </Suspense>
    </Layout>
  );
}
export default App;
