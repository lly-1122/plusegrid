import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react';
import {
  AlertCircle,
  AlertTriangle,
  ArrowRight,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Globe,
  HardDrive,
  HeartPulse,
  Plus,
  Router,
  Server,
  ShieldAlert,
} from 'lucide-react';
import { api, formatBytesRate, formatClock } from '../api/client';
import { HealthGauge } from '../components/HealthGauge';
import { OverviewTrendChart, type TrendSeries } from '../components/OverviewTrendChart';
import { TopologyStrip } from '../components/TopologyStrip';
import { Button, DropdownMenu, Segmented } from '../components/ui';
import { useI18n } from '../i18n';
import { localizeIncidentText } from '../i18n/incidentText';
import type {
  FleetSummary,
  HostOverview,
  Incident,
  IncidentSummary,
  MonitorListItem,
  MonitorsSummary,
} from '../types/monitor';

interface OverviewPageProps {
  serverHosts: HostOverview[];
  networkDevices: HostOverview[];
  serverSummary: FleetSummary;
  monitors: MonitorListItem[];
  monitorSummary: MonitorsSummary;
  incidentSummary: IncidentSummary;
  activeIncidents: Incident[];
  networkDeviceIds: Set<string>;
  incidentLiveTick: number;
  loading: boolean;
  onSelectHost: (id: string) => void;
  onSelectNetwork: (id: string) => void;
  onSelectMonitor: (id: string) => void;
  onSelectIncident: (id: string) => void;
  onNavigateTab: (tab: 'hosts' | 'network' | 'monitors' | 'incidents') => void;
  onAddHost: () => void;
  onAddDevice: () => void;
  onAddMonitor: () => void;
}

interface AttentionItem {
  id: string;
  priority: number; // lower = higher priority
  level: 'critical' | 'warning' | 'notice';
  badge: string;
  title: string;
  desc: string;
  onClick: () => void;
}

const BUCKET_COUNT = 48; // 48 x 30min = 24h
const BUCKET_SEC = 1800;

function resolveRole(h: HostOverview): 'gateway' | 'ap' | 'generic' {
  const r = (h.router?.role || h.config.router_role || '').toLowerCase();
  if (r === 'gateway') return 'gateway';
  if (r === 'ap') return 'ap';
  return 'generic';
}

export function OverviewPage({
  serverHosts,
  networkDevices,
  serverSummary,
  monitors,
  monitorSummary,
  incidentSummary,
  activeIncidents,
  networkDeviceIds,
  incidentLiveTick,
  loading,
  onSelectHost,
  onSelectNetwork,
  onSelectMonitor,
  onSelectIncident,
  onNavigateTab,
  onAddHost,
  onAddDevice,
  onAddMonitor,
}: OverviewPageProps) {
  const { locale, t, formatRelativeTime, formatDurationSec, statusLabel, entityTypeLabel } = useI18n();
  const [recentIncidents, setRecentIncidents] = useState<Incident[]>([]);
  const [stoppedContainerNames, setStoppedContainerNames] = useState<Record<string, string[]>>({});
  const [nowSec, setNowSec] = useState(() => Math.floor(Date.now() / 1000));
  const [chartMode, setChartMode] = useState<'line' | 'bar'>('line');
  const [chartSeries, setChartSeries] = useState<'flow' | 'level'>('flow');

  const fetchHistory = useCallback(async () => {
    try {
      const res = await api.listIncidents({ limit: 200 });
      setRecentIncidents(res.incidents ?? []);
      setNowSec(Math.floor(Date.now() / 1000));
    } catch {
      // ignore transient error
    }
  }, []);

  useEffect(() => {
    fetchHistory();
    const timer = window.setInterval(fetchHistory, 60000);
    return () => window.clearInterval(timer);
  }, [fetchHistory, incidentLiveTick]);

  // Lazily resolve exact exited container names only for hosts with stopped containers
  const hostsWithStoppedKey = useMemo(
    () =>
      serverHosts
        .filter((h) => h.status === 'online' && h.containers_total > h.containers_running)
        .map((h) => `${h.id}:${h.containers_running}/${h.containers_total}`)
        .join(','),
    [serverHosts],
  );

  useEffect(() => {
    const targets = serverHosts
      .filter((h) => h.status === 'online' && h.containers_total > h.containers_running)
      .slice(0, 4);
    if (targets.length === 0) {
      setStoppedContainerNames({});
      return;
    }
    let cancelled = false;
    Promise.all(
      targets.map(async (h) => {
        try {
          const detail = await api.getHost(h.id);
          const stopped = (detail.containers ?? [])
            .filter((c) => c.state.toLowerCase() !== 'running')
            .map((c) => c.name.replace(/^\//, ''));
          return [h.id, stopped] as [string, string[]];
        } catch {
          return [h.id, []] as [string, string[]];
        }
      }),
    ).then((entries) => {
      if (cancelled) return;
      const next: Record<string, string[]> = {};
      for (const [id, names] of entries) {
        if (names.length > 0) next[id] = names;
      }
      setStoppedContainerNames(next);
    });
    return () => {
      cancelled = true;
    };
  }, [hostsWithStoppedKey]); // eslint-disable-line react-hooks/exhaustive-deps

  // Aggregate Network Layer stats
  const netStats = useMemo(() => {
    let online = 0;
    let offline = 0;
    let guardOk = 0;
    let guardTotal = 0;
    let ctEntries = 0;
    let ctLimit = 0;
    let ctGatewayId: string | null = null;
    let ctTop: NonNullable<HostOverview['router']>['conntrack_top'] | null = null;
    let wifiClients = 0;
    let hasWifi = false;
    let gwRx = 0;
    let gwTx = 0;

    const gateways = networkDevices.filter((d) => resolveRole(d) !== 'ap');
    const primaryGw = gateways[0] ?? networkDevices[0];
    if (primaryGw?.latest) {
      gwRx = primaryGw.latest.net_rx_bps;
      gwTx = primaryGw.latest.net_tx_bps;
    }

    for (const d of networkDevices) {
      if (d.status === 'online') online++;
      else if (d.status === 'offline') offline++;

      const r = d.router;
      if (!r || d.status !== 'online') continue;
      if (r.has_campus_guards) {
        const checks = [r.ua3f_up, r.ttl_hl_128_ok, r.wan6_keepalive_ok, r.campus_auth_ok].filter((v) => v >= 0);
        guardTotal += checks.length;
        guardOk += checks.filter((v) => v === 1).length;
      }
      if (r.conntrack_limit > 0 && r.conntrack_entries >= ctEntries) {
        ctEntries = r.conntrack_entries;
        ctLimit = r.conntrack_limit;
        ctGatewayId = d.id;
        ctTop = r.conntrack_top ?? null;
      }
      if (r.role === 'ap' || r.wifi_radio_up >= 0) {
        hasWifi = true;
        wifiClients += r.wifi_clients_count;
      }
    }

    return {
      total: networkDevices.length,
      online,
      offline,
      guardOk,
      guardTotal,
      ctEntries,
      ctLimit,
      ctGatewayId,
      ctTop,
      wifiClients,
      hasWifi,
      gwRx,
      gwTx,
    };
  }, [networkDevices]);

  // Nearest TLS certificate expiry across all monitors
  const nearestTlsDays = useMemo(() => {
    let best: number | null = null;
    for (const m of monitors) {
      if (m.tls_expiry_at > 0) {
        if (best === null || m.tls_days_left < best) best = m.tls_days_left;
      }
    }
    return best;
  }, [monitors]);

  // Build prioritized Attention List (active incidents + proactive risks)
  const attentionItems = useMemo<AttentionItem[]>(() => {
    const items: AttentionItem[] = [];
    const activeEntityKeys = new Set<string>();

    // 1. Active incidents
    const sortedActive = [...activeIncidents].sort((a, b) => {
      if (a.severity !== b.severity) return a.severity === 'critical' ? -1 : 1;
      return b.triggered_at - a.triggered_at;
    });
    for (const inc of sortedActive) {
      const isNet = inc.entity_type === 'host' && networkDeviceIds.has(inc.entity_id);
      const loc = localizeIncidentText(inc, locale, isNet);
      activeEntityKeys.add(`${inc.entity_type}:${inc.entity_id}`);
      items.push({
        id: `inc-${inc.id}`,
        priority: inc.severity === 'critical' ? 0 : 1,
        level: inc.severity === 'critical' ? 'critical' : 'warning',
        badge: t('overview.attention.activeAlert'),
        title: loc.title,
        desc: `${entityTypeLabel(isNet ? 'network' : inc.entity_type)} · ${inc.entity_name} · ${formatRelativeTime(inc.triggered_at)}`,
        onClick: () => onSelectIncident(inc.id),
      });
    }

    // 2. Network device risks
    for (const d of networkDevices) {
      if (d.status === 'offline' && !activeEntityKeys.has(`host:${d.id}`)) {
        items.push({
          id: `net-off-${d.id}`,
          priority: 2,
          level: 'critical',
          badge: t('overview.attention.risk'),
          title: t('overview.attention.nodeOffline', { name: d.name }),
          desc: t('overview.attention.nodeOfflineDesc', { time: formatRelativeTime(d.last_seen_at) }),
          onClick: () => onSelectNetwork(d.id),
        });
        continue;
      }
      if (d.status === 'online' && d.router) {
        if (d.router.has_campus_guards && !d.router.guards_ok) {
          items.push({
            id: `net-guard-${d.id}`,
            priority: 3,
            level: 'warning',
            badge: t('overview.attention.risk'),
            title: t('overview.attention.guardBad', { name: d.name }),
            desc: t('overview.attention.guardBadDesc'),
            onClick: () => onSelectNetwork(d.id),
          });
        }
        if (
          d.router.conntrack_limit > 0 &&
          (d.router.conntrack_entries >= 4000 || d.router.conntrack_entries / d.router.conntrack_limit >= 0.7)
        ) {
          const pct = Math.round((d.router.conntrack_entries / d.router.conntrack_limit) * 100);
          items.push({
            id: `net-ct-${d.id}`,
            priority: 4,
            level: 'warning',
            badge: t('overview.attention.risk'),
            title: t('overview.attention.conntrackHigh', {
              name: d.name,
              used: d.router.conntrack_entries.toLocaleString(),
            }),
            desc: t('overview.attention.conntrackHighDesc', {
              pct,
              limit: d.router.conntrack_limit.toLocaleString(),
            }),
            onClick: () => onSelectNetwork(d.id),
          });
        }
      }
    }

    // 3. Server host & container risks
    for (const h of serverHosts) {
      if (h.status === 'offline' && !activeEntityKeys.has(`host:${h.id}`)) {
        items.push({
          id: `host-off-${h.id}`,
          priority: 2,
          level: 'critical',
          badge: t('overview.attention.risk'),
          title: t('overview.attention.nodeOffline', { name: h.name }),
          desc: t('overview.attention.nodeOfflineDesc', { time: formatRelativeTime(h.last_seen_at) }),
          onClick: () => onSelectHost(h.id),
        });
        continue;
      }
      if (h.status === 'online') {
        const stoppedCount = Math.max(0, h.containers_total - h.containers_running);
        if (stoppedCount > 0) {
          const names = stoppedContainerNames[h.id];
          items.push({
            id: `host-ct-${h.id}`,
            priority: 5,
            level: 'warning',
            badge: t('overview.attention.risk'),
            title:
              names && names.length > 0
                ? t('overview.attention.containerStopped', {
                    names: names.slice(0, 2).join(', ') + (names.length > 2 ? ` +${names.length - 2}` : ''),
                    host: h.name,
                  })
                : t('overview.attention.containerStoppedCount', { n: stoppedCount, host: h.name }),
            desc: t('overview.attention.containerStoppedDesc', {
              running: h.containers_running,
              total: h.containers_total,
            }),
            onClick: () => onSelectHost(h.id),
          });
        }
        if (h.latest && h.latest.disk_pct >= 85) {
          items.push({
            id: `host-disk-${h.id}`,
            priority: 5,
            level: 'warning',
            badge: t('overview.attention.risk'),
            title: t('overview.attention.diskHigh', { host: h.name, pct: h.latest.disk_pct.toFixed(0) }),
            desc: t('overview.attention.diskHighDesc'),
            onClick: () => onSelectHost(h.id),
          });
        }
        if (h.latest && h.latest.mem_pct >= 90) {
          items.push({
            id: `host-mem-${h.id}`,
            priority: 5,
            level: 'warning',
            badge: t('overview.attention.risk'),
            title: t('overview.attention.memHigh', { host: h.name, pct: h.latest.mem_pct.toFixed(0) }),
            desc: t('overview.attention.memHighDesc'),
            onClick: () => onSelectHost(h.id),
          });
        }
      }
    }

    // 4. Probe & TLS risks
    for (const m of monitors) {
      if (m.enabled && (m.status === 'down' || m.status === 'degraded') && !activeEntityKeys.has(`probe:${m.id}`)) {
        items.push({
          id: `mon-down-${m.id}`,
          priority: m.status === 'down' ? 2 : 4,
          level: m.status === 'down' ? 'critical' : 'warning',
          badge: t('overview.attention.risk'),
          title: t('overview.attention.probeDown', { name: m.name, status: statusLabel(m.status) }),
          desc: m.last_error || m.target,
          onClick: () => onSelectMonitor(m.id),
        });
      }
      if (m.tls_expiry_at > 0) {
        const warnDays = m.config.cert_warn_days ?? 14;
        if (m.tls_days_left <= 0) {
          items.push({
            id: `mon-cert-exp-${m.id}`,
            priority: 3,
            level: 'critical',
            badge: t('overview.attention.risk'),
            title: t('overview.attention.certExpired', { name: m.name, days: m.tls_days_left }),
            desc: m.target,
            onClick: () => onSelectMonitor(m.id),
          });
        } else if (m.tls_days_left <= warnDays) {
          items.push({
            id: `mon-cert-warn-${m.id}`,
            priority: 5,
            level: 'warning',
            badge: t('overview.attention.risk'),
            title: t('overview.attention.certExpiring', { name: m.name, days: m.tls_days_left }),
            desc: m.target,
            onClick: () => onSelectMonitor(m.id),
          });
        }
      }
      if (!m.enabled || m.status === 'paused') {
        items.push({
          id: `mon-paused-${m.id}`,
          priority: 8,
          level: 'notice',
          badge: t('overview.attention.notice'),
          title: t('overview.attention.probePaused', { name: m.name }),
          desc: t('overview.attention.probePausedDesc'),
          onClick: () => onSelectMonitor(m.id),
        });
      }
    }

    return items.sort((a, b) => a.priority - b.priority);
  }, [
    activeIncidents,
    networkDevices,
    serverHosts,
    monitors,
    networkDeviceIds,
    stoppedContainerNames,
    locale,
    t,
    entityTypeLabel,
    formatRelativeTime,
    statusLabel,
    onSelectIncident,
    onSelectNetwork,
    onSelectHost,
    onSelectMonitor,
  ]);

  // Build 24-hour status timeline rows across all assets (Routers -> Hosts -> Probes)
  const timelineRows = useMemo(() => {
    const windowEnd = nowSec;
    const windowStart = windowEnd - BUCKET_COUNT * BUCKET_SEC;

    type RowAsset = {
      id: string;
      name: string;
      kind: 'network' | 'host' | 'probe';
      paused?: boolean;
      onClick: () => void;
    };

    const sortedNet = [...networkDevices].sort((a, b) => {
      const ra = resolveRole(a) === 'gateway' ? 0 : resolveRole(a) === 'ap' ? 1 : 2;
      const rb = resolveRole(b) === 'gateway' ? 0 : resolveRole(b) === 'ap' ? 1 : 2;
      return ra !== rb ? ra - rb : a.name.localeCompare(b.name);
    });

    const assets: RowAsset[] = [
      ...sortedNet.map((d) => ({
        id: d.id,
        name: d.name,
        kind: 'network' as const,
        onClick: () => onSelectNetwork(d.id),
      })),
      ...serverHosts.map((h) => ({
        id: h.id,
        name: h.name,
        kind: 'host' as const,
        onClick: () => onSelectHost(h.id),
      })),
      ...monitors.map((m) => ({
        id: m.id,
        name: m.name,
        kind: 'probe' as const,
        paused: !m.enabled || m.status === 'paused',
        onClick: () => onSelectMonitor(m.id),
      })),
    ];

    // Filter incidents that overlap the 24h window
    const inWindow = recentIncidents.filter((inc) => {
      const end = inc.resolved_at && inc.resolved_at > 0 ? inc.resolved_at : windowEnd;
      return end >= windowStart && inc.triggered_at <= windowEnd;
    });

    return assets.map((asset) => {
      const matched = inWindow.filter((inc) => {
        if (asset.kind === 'probe') return inc.entity_type === 'probe' && inc.entity_id === asset.id;
        return (
          (inc.entity_type === 'host' && inc.entity_id === asset.id) ||
          (inc.entity_type === 'container' && inc.entity_id.startsWith(`${asset.id}:`))
        );
      });

      const buckets = Array.from({ length: BUCKET_COUNT }, (_, idx) => {
        const bStart = windowStart + idx * BUCKET_SEC;
        const bEnd = bStart + BUCKET_SEC;
        let state: 'ok' | 'warn' | 'critical' | 'paused' = asset.paused ? 'paused' : 'ok';
        const titles: string[] = [];

        for (const inc of matched) {
          const incEnd = inc.resolved_at && inc.resolved_at > 0 ? inc.resolved_at : windowEnd;
          if (inc.triggered_at < bEnd && incEnd >= bStart) {
            const loc = localizeIncidentText(inc, locale, asset.kind === 'network');
            if (!titles.includes(loc.title)) titles.push(loc.title);
            if (inc.severity === 'critical') state = 'critical';
            else if (state !== 'critical') state = 'warn';
          }
        }

        const fromStr = formatClock(bStart, false).slice(0, 5);
        const toStr = formatClock(bEnd, false).slice(0, 5);
        const tooltip =
          titles.length > 0
            ? `${fromStr} – ${toStr}\n${titles.join('\n')}`
            : state === 'paused'
              ? t('overview.timeline.bucketPaused', { from: fromStr, to: toStr })
              : t('overview.timeline.bucketOk', { from: fromStr, to: toStr });

        return { idx, state, tooltip };
      });

      return {
        ...asset,
        alertCount24h: matched.length,
        buckets,
      };
    });
  }, [networkDevices, serverHosts, monitors, recentIncidents, nowSec, locale, t, onSelectNetwork, onSelectHost, onSelectMonitor]);

  // 24h alert trend buckets aligned to wall-clock half hours (48 x 30min)
  const trend = useMemo(() => {
    const end = Math.ceil(nowSec / BUCKET_SEC) * BUCKET_SEC;
    const start = end - BUCKET_COUNT * BUCKET_SEC;
    const starts = Array.from({ length: BUCKET_COUNT }, (_, i) => start + i * BUCKET_SEC);
    const triggered = new Array<number>(BUCKET_COUNT).fill(0);
    const resolved = new Array<number>(BUCKET_COUNT).fill(0);
    const critical = new Array<number>(BUCKET_COUNT).fill(0);
    const warning = new Array<number>(BUCKET_COUNT).fill(0);
    const bucketOf = (ts: number) =>
      Math.max(0, Math.min(BUCKET_COUNT - 1, Math.floor((ts - start) / BUCKET_SEC)));
    for (const inc of recentIncidents) {
      if (inc.triggered_at >= start && inc.triggered_at < end) {
        const idx = bucketOf(inc.triggered_at);
        triggered[idx] += 1;
        if (inc.severity === 'critical') critical[idx] += 1;
        else warning[idx] += 1;
      }
      if (inc.resolved_at && inc.resolved_at >= start && inc.resolved_at < end) {
        resolved[bucketOf(inc.resolved_at)] += 1;
      }
    }
    return { starts, triggered, resolved, critical, warning };
  }, [recentIncidents, nowSec]);

  // Global posture counts
  const totalNodes = serverHosts.length + networkDevices.length;
  const onlineNodes = serverSummary.online + netStats.online;
  const offlineNodes = serverSummary.offline + netStats.offline;
  const criticalCount = incidentSummary.critical;
  const actionableCount = attentionItems.filter((i) => i.level !== 'notice').length;

  const bannerTone: 'critical' | 'warning' | 'healthy' | 'empty' =
    totalNodes === 0 && monitors.length === 0
      ? 'empty'
      : criticalCount > 0 || offlineNodes > 0
        ? 'critical'
        : incidentSummary.active_total > 0 || actionableCount > 0
          ? 'warning'
          : 'healthy';

  const monSummaryStr =
    monitorSummary.total === 0
      ? t('overview.banner.monNone')
      : monitorSummary.paused === monitorSummary.total
        ? monitorSummary.paused === 1
          ? t('overview.banner.monPausedOne')
          : t('overview.banner.monPaused', { n: monitorSummary.paused })
        : t('overview.banner.monUp', { up: monitorSummary.up, total: monitorSummary.total });

  const latestSix = recentIncidents.slice(0, 6);
  const resolved24hCount = useMemo(
    () =>
      recentIncidents.filter(
        (inc) => inc.status === 'resolved' && inc.resolved_at && inc.resolved_at >= nowSec - 86400,
      ).length,
    [recentIncidents, nowSec],
  );

  const onlineRatio = totalNodes > 0 ? onlineNodes / totalNodes : 0;
  const onlinePctLabel = totalNodes > 0 ? `${(onlineRatio * 100).toFixed(1)}%` : '—';

  const toneDot = (total: number, ok: number) =>
    total <= 0
      ? 'bg-[var(--pg-text-muted)]'
      : ok >= total
        ? 'bg-[var(--pg-ok-solid)]'
        : ok <= 0
          ? 'bg-[var(--pg-danger-solid)]'
          : 'bg-[var(--pg-warn-solid)]';

  const deckTiles = [
    {
      id: 'hosts',
      icon: <Server className="w-4 h-4" />,
      label: t('overview.deck.tileHosts'),
      meta: `${serverSummary.online}/${serverSummary.total}`,
      dot: toneDot(serverSummary.total, serverSummary.online),
      onClick: () => onNavigateTab('hosts'),
    },
    {
      id: 'network',
      icon: <Router className="w-4 h-4" />,
      label: t('overview.deck.tileNetwork'),
      meta: `${netStats.online}/${netStats.total}`,
      dot: toneDot(netStats.total, netStats.online),
      onClick: () => onNavigateTab('network'),
    },
    {
      id: 'monitors',
      icon: <Globe className="w-4 h-4" />,
      label: t('overview.deck.tileMonitors'),
      meta: `${monitorSummary.up}/${monitorSummary.total}`,
      dot: toneDot(monitorSummary.total - monitorSummary.paused, monitorSummary.up),
      onClick: () => onNavigateTab('monitors'),
    },
    {
      id: 'incidents',
      icon: <ShieldAlert className="w-4 h-4" />,
      label: t('overview.deck.tileIncidents'),
      meta: `${incidentSummary.active_total}`,
      dot:
        incidentSummary.active_total === 0
          ? 'bg-[var(--pg-ok-solid)]'
          : incidentSummary.critical > 0
            ? 'bg-[var(--pg-danger-solid)]'
            : 'bg-[var(--pg-warn-solid)]',
      onClick: () => onNavigateTab('incidents'),
    },
  ];

  const kpis: {
    id: string;
    label: string;
    color: string;
    value: string | number;
    suffix?: string;
    onClick: () => void;
  }[] = [
    {
      id: 'nodes',
      label: t('overview.kpi.nodes'),
      color: 'var(--pg-info)',
      value: onlineNodes,
      suffix: totalNodes > 0 ? `/ ${totalNodes}` : undefined,
      onClick: () => onNavigateTab('hosts'),
    },
    {
      id: 'active',
      label: t('overview.kpi.activeAlerts'),
      color: 'var(--pg-danger)',
      value: incidentSummary.active_total,
      onClick: () => onNavigateTab('incidents'),
    },
    {
      id: 'triggered',
      label: t('overview.kpi.triggered24h'),
      color: 'var(--pg-warn)',
      value: incidentSummary.triggered_24h,
      onClick: () => onNavigateTab('incidents'),
    },
    {
      id: 'mttr',
      label: t('overview.kpi.mttr'),
      color: 'var(--pg-violet)',
      value: incidentSummary.avg_mttr_24h_sec > 0 ? formatDurationSec(incidentSummary.avg_mttr_24h_sec) : '—',
      onClick: () => onNavigateTab('incidents'),
    },
    {
      id: 'uptime',
      label: t('overview.kpi.uptime'),
      color: 'var(--pg-ok)',
      value:
        monitorSummary.total > 0 && monitorSummary.paused < monitorSummary.total
          ? `${monitorSummary.uptime_24h.toFixed(2)}%`
          : '—',
      onClick: () => onNavigateTab('monitors'),
    },
  ];

  const trendSeries: TrendSeries[] =
    chartSeries === 'flow'
      ? [
          { key: 'triggered', label: t('overview.chart.triggered'), color: 'var(--pg-chart-1)', values: trend.triggered },
          { key: 'resolved', label: t('overview.chart.resolved'), color: 'var(--pg-chart-2)', values: trend.resolved },
        ]
      : [
          { key: 'critical', label: t('overview.chart.critical'), color: 'var(--pg-chart-1)', values: trend.critical },
          { key: 'warning', label: t('overview.chart.warning'), color: 'var(--pg-chart-4)', values: trend.warning },
        ];

  let resAlert: { text: string; tone: 'danger' | 'warn' } | null = null;
  if (offlineNodes > 0) resAlert = { text: t('overview.res.alertOffline', { n: offlineNodes }), tone: 'danger' };
  else if (criticalCount > 0) resAlert = { text: t('overview.res.alertAttention', { n: actionableCount }), tone: 'danger' };
  else if (actionableCount > 0) resAlert = { text: t('overview.res.alertAttention', { n: actionableCount }), tone: 'warn' };

  const ctTotal = serverSummary.containers_total;
  const ctRun = serverSummary.containers_running;
  const ctBlocks = Math.min(Math.max(ctTotal, 0), 16);
  const ctFilled = ctTotal > 0 ? Math.round((ctRun / ctTotal) * ctBlocks) : 0;

  const layerCols: {
    id: string;
    icon: ReactNode;
    title: string;
    sub: string;
    onClick: () => void;
    rows: { label: string; value: ReactNode; tone?: string }[];
  }[] = [
    {
      id: 'network',
      icon: <Router className="w-4 h-4" />,
      title: t('overview.layer.network'),
      sub: t('overview.layer.online', { online: netStats.online, total: netStats.total }),
      onClick: () => onNavigateTab('network'),
      rows: [
        {
          label: t('overview.layer.throughput'),
          value: `↓${formatBytesRate(netStats.gwRx)} · ↑${formatBytesRate(netStats.gwTx)}`,
        },
        {
          label: t('overview.layer.conntrack'),
          value:
            netStats.ctLimit > 0
              ? `${netStats.ctEntries.toLocaleString()} / ${netStats.ctLimit.toLocaleString()}`
              : '—',
        },
        {
          label: t('overview.layer.guardWifi'),
          value: (
            <>
              {netStats.guardTotal > 0 ? (
                <span
                  className={
                    netStats.guardOk === netStats.guardTotal
                      ? 'text-[var(--pg-ok)]'
                      : 'text-[var(--pg-danger)]'
                  }
                >
                  {t('overview.layer.guardSummary', { ok: netStats.guardOk, total: netStats.guardTotal })}
                </span>
              ) : null}
              {netStats.guardTotal > 0 && netStats.hasWifi ? ' · ' : ''}
              {netStats.hasWifi
                ? t('overview.layer.wifiClients', { n: netStats.wifiClients })
                : netStats.guardTotal === 0
                  ? '—'
                  : ''}
            </>
          ),
        },
      ],
    },
    {
      id: 'compute',
      icon: <Server className="w-4 h-4" />,
      title: t('overview.layer.compute'),
      sub: t('overview.layer.online', { online: serverSummary.online, total: serverSummary.total }),
      onClick: () => onNavigateTab('hosts'),
      rows: [
        {
          label: t('overview.layer.avgCpu'),
          value: serverSummary.online > 0 ? `${serverSummary.avg_cpu.toFixed(1)}%` : '—',
        },
        {
          label: t('overview.layer.avgMem'),
          value: serverSummary.online > 0 ? `${serverSummary.avg_mem.toFixed(1)}%` : '—',
        },
        {
          label: t('overview.layer.containers'),
          value:
            serverSummary.containers_total > 0
              ? t('overview.layer.ctRunning', {
                  run: serverSummary.containers_running,
                  total: serverSummary.containers_total,
                })
              : '—',
          tone:
            serverSummary.containers_total > serverSummary.containers_running
              ? 'text-[var(--pg-warn)]'
              : undefined,
        },
      ],
    },
    {
      id: 'service',
      icon: <Globe className="w-4 h-4" />,
      title: t('overview.layer.service'),
      sub:
        monitorSummary.paused === monitorSummary.total && monitorSummary.total > 0
          ? t('overview.layer.pausedNote', { n: monitorSummary.paused })
          : `${monitorSummary.up}/${monitorSummary.total} ${t('status.up')}`,
      onClick: () => onNavigateTab('monitors'),
      rows: [
        {
          label: t('overview.layer.uptime24h'),
          value:
            monitorSummary.total > 0 && monitorSummary.paused < monitorSummary.total
              ? `${monitorSummary.uptime_24h.toFixed(2)}%`
              : '—',
        },
        {
          label: t('overview.layer.avgLatency'),
          value: monitorSummary.avg_latency_ms > 0 ? `${Math.round(monitorSummary.avg_latency_ms)} ms` : '—',
        },
        {
          label: t('overview.layer.nearestTls'),
          value: nearestTlsDays !== null ? t('overview.layer.tlsDays', { days: nearestTlsDays }) : '—',
          tone: nearestTlsDays !== null && nearestTlsDays <= 14 ? 'text-[var(--pg-warn)]' : undefined,
        },
      ],
    },
  ];

  return (
    <div className="space-y-6">
      <div className="grid grid-cols-1 xl:grid-cols-[minmax(0,1fr)_288px] gap-y-7">
        {/* ① Overview deck — AgentMail promo-card analogue: status statement + quick-jump tiles */}
        <section className="rounded-[8px] border border-[var(--pg-border-subtle)] bg-[var(--pg-deck)] p-5 min-w-0">
          <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2">
            <div className="flex items-start gap-3 min-w-0">
              <div
                className={`w-8 h-8 rounded-[6px] shrink-0 flex items-center justify-center bg-[var(--pg-deck-tile)] ${
                  bannerTone === 'critical'
                    ? 'text-[var(--pg-danger)]'
                    : bannerTone === 'warning'
                      ? 'text-[var(--pg-warn)]'
                      : bannerTone === 'empty'
                        ? 'text-[var(--pg-text-muted)]'
                        : 'text-[var(--pg-ok)]'
                }`}
              >
                {bannerTone === 'critical' ? (
                  <ShieldAlert className="w-[18px] h-[18px]" />
                ) : bannerTone === 'warning' ? (
                  <AlertTriangle className="w-[18px] h-[18px]" />
                ) : (
                  <CheckCircle2 className="w-[18px] h-[18px]" />
                )}
              </div>
              <div className="min-w-0">
                <div className="text-[15px] leading-6 font-medium text-[var(--pg-text)]">
                  {bannerTone === 'empty'
                    ? t('overview.banner.empty')
                    : criticalCount > 0
                      ? t('overview.banner.critical', { n: criticalCount })
                      : actionableCount > 0
                        ? actionableCount === 1
                          ? t('overview.banner.attentionOne')
                          : t('overview.banner.attention', { n: actionableCount })
                        : t('overview.banner.healthy')}
                </div>
                <div className="text-xs leading-5 text-[var(--pg-text-secondary)] tabular-nums mt-0.5">
                  {t('overview.banner.summary', {
                    online: onlineNodes,
                    total: totalNodes,
                    ctRun: serverSummary.containers_running,
                    ctTotal: serverSummary.containers_total,
                    monSummary: monSummaryStr,
                  })}
                </div>
                {activeIncidents.length > 0 && (
                  <div className="mt-2 flex flex-wrap gap-1.5">
                    {activeIncidents.slice(0, 2).map((inc) => {
                      const isNet = inc.entity_type === 'host' && networkDeviceIds.has(inc.entity_id);
                      const loc = localizeIncidentText(inc, locale, isNet);
                      return (
                        <button
                          key={inc.id}
                          type="button"
                          onClick={() => onSelectIncident(inc.id)}
                          className={`inline-flex items-center gap-1.5 px-2 py-0.5 rounded-[4px] text-[11px] font-medium transition-colors duration-150 max-w-full outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)] ${
                            inc.severity === 'critical'
                              ? 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)] border border-[var(--pg-danger-border)]'
                              : 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)] border border-[var(--pg-warn-border)]'
                          }`}
                        >
                          <span className="truncate">{loc.title}</span>
                          <ArrowRight className="w-3 h-3 shrink-0" />
                        </button>
                      );
                    })}
                  </div>
                )}
              </div>
            </div>
            <button
              type="button"
              onClick={() => onNavigateTab('incidents')}
              className="inline-flex items-center gap-1 text-[13px] text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] py-0.5 rounded-[4px] transition-colors duration-150 outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)] whitespace-nowrap"
            >
              {t('overview.head.viewIncidents')} <ArrowRight className="w-3.5 h-3.5" />
            </button>
          </div>

          <div className="mt-4 grid grid-cols-2 sm:grid-cols-4 gap-2">
            {deckTiles.map((tile) => (
              <button
                key={tile.id}
                type="button"
                onClick={tile.onClick}
                className="group h-10 rounded-[8px] bg-[var(--pg-deck-tile)] hover:bg-[var(--pg-deck-tile-hover)] px-3 flex items-center gap-2 min-w-0 text-left transition-colors duration-150 outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)]"
              >
                <span className="shrink-0 text-[var(--pg-text-secondary)] group-hover:text-[var(--pg-text)] transition-colors duration-150">
                  {tile.icon}
                </span>
                <span className="text-sm font-medium text-[var(--pg-text)] truncate">{tile.label}</span>
                <span className="ml-auto shrink-0 inline-flex items-center gap-1.5 text-[11px] tabular-nums text-[var(--pg-text-secondary)]">
                  <span className={`w-1.5 h-1.5 rounded-full ${tile.dot}`} />
                  {tile.meta}
                  <ArrowRight className="w-3.5 h-3.5 text-[var(--pg-text-muted)] group-hover:text-[var(--pg-text)] transition-colors duration-150" />
                </span>
              </button>
            ))}
          </div>
        </section>

        {/* Rail top: two set-up CTA cards (AgentMail "Set up a webhook / Add a custom domain" analogue) */}
        <aside className="flex flex-col gap-2.5 xl:pl-6 min-w-0">
          <button
            type="button"
            onClick={onAddHost}
            className="group flex-1 min-h-[64px] w-full rounded-[8px] border border-[var(--pg-border-subtle)] bg-[var(--pg-deck)] hover:bg-[var(--pg-deck-tile)] px-3.5 py-2.5 flex items-center gap-3 text-left transition-colors duration-150 outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)]"
          >
            <span className="w-7 h-7 rounded-[6px] bg-[var(--pg-deck-icon)] flex items-center justify-center shrink-0 text-[var(--pg-text-secondary)] group-hover:text-[var(--pg-text)] transition-colors duration-150">
              <Server className="w-4 h-4" />
            </span>
            <span className="min-w-0 flex-1">
              <span className="block text-sm font-medium leading-5 text-[var(--pg-text)]">{t('layout.addHost')}</span>
              <span className="block text-xs leading-4 text-[var(--pg-text-secondary)] truncate mt-0.5">
                {t('overview.cta.addHostDesc')}
              </span>
            </span>
            <ArrowRight className="w-4 h-4 text-[var(--pg-text-muted)] group-hover:text-[var(--pg-text)] shrink-0 transition-colors duration-150" />
          </button>
          <button
            type="button"
            onClick={onAddMonitor}
            className="group flex-1 min-h-[64px] w-full rounded-[8px] border border-[var(--pg-border-subtle)] bg-[var(--pg-deck)] hover:bg-[var(--pg-deck-tile)] px-3.5 py-2.5 flex items-center gap-3 text-left transition-colors duration-150 outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)]"
          >
            <span className="w-7 h-7 rounded-[6px] bg-[var(--pg-deck-icon)] flex items-center justify-center shrink-0 text-[var(--pg-text-secondary)] group-hover:text-[var(--pg-text)] transition-colors duration-150">
              <Globe className="w-4 h-4" />
            </span>
            <span className="min-w-0 flex-1">
              <span className="block text-sm font-medium leading-5 text-[var(--pg-text)]">{t('layout.addMonitor')}</span>
              <span className="block text-xs leading-4 text-[var(--pg-text-secondary)] truncate mt-0.5">
                {t('overview.cta.addMonitorDesc')}
              </span>
            </span>
            <ArrowRight className="w-4 h-4 text-[var(--pg-text-muted)] group-hover:text-[var(--pg-text)] shrink-0 transition-colors duration-150" />
          </button>
        </aside>

        {/* ② Main column */}
        <div className="min-w-0 xl:pr-6">
          {/* Heading row: "Still at it, ha?" analogue */}
          <div className="flex flex-wrap items-end justify-between gap-3">
            <div className="min-w-0">
              <h1 className="text-[24px] leading-8 font-medium tracking-[-0.6px] text-[var(--pg-text)]">
                {t('nav.overview')}
              </h1>
              <p className="text-[13px] leading-5 text-[var(--pg-text-muted)] mt-1">{t('page.sub.overview')}</p>
            </div>
            <DropdownMenu
              widthClass="w-64"
              items={[
                {
                  id: 'add-host',
                  label: t('layout.addHost'),
                  desc: t('layout.addHostDesc'),
                  icon: <Server className="w-4 h-4 text-[var(--pg-accent)]" />,
                  onClick: onAddHost,
                },
                {
                  id: 'add-network',
                  label: t('layout.addNetwork'),
                  desc: t('layout.addNetworkDesc'),
                  icon: <Router className="w-4 h-4 text-[var(--pg-accent)]" />,
                  onClick: onAddDevice,
                },
                {
                  id: 'add-monitor',
                  label: t('layout.addMonitor'),
                  desc: t('layout.addMonitorDesc'),
                  icon: <Globe className="w-4 h-4 text-[var(--pg-accent)]" />,
                  onClick: onAddMonitor,
                },
              ]}
              trigger={({ open, toggle }) => (
                <Button
                  variant="primary"
                  size="md"
                  icon={<Plus className="w-3.5 h-3.5" />}
                  iconRight={<ChevronDown className="w-3.5 h-3.5 opacity-80" />}
                  aria-expanded={open}
                  aria-haspopup="menu"
                  onClick={toggle}
                >
                  {t('layout.add')}
                </Button>
              )}
            />
          </div>

          {/* KPI strip — five bordered cells with coloured squares */}
          <section className="mt-4 rounded-[8px] border border-[var(--pg-border)] bg-[var(--pg-border)] overflow-hidden grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-5 gap-px">
            {kpis.map((k) => (
              <button
                key={k.id}
                type="button"
                onClick={k.onClick}
                className="group text-left bg-[var(--pg-canvas)] hover:bg-[var(--pg-surface-hover)] px-4 py-[14px] min-w-0 transition-colors duration-150 outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--pg-focus-ring)]"
              >
                <span className="flex items-center gap-2 text-sm leading-5 text-[var(--pg-text-muted)]">
                  <span className="w-2 h-2 rounded-[2px] shrink-0" style={{ backgroundColor: k.color }} />
                  <span className="truncate">{k.label}</span>
                </span>
                <span className="mt-1.5 flex items-baseline gap-1.5">
                  <span className="pg-kpi-num text-[var(--pg-text)] whitespace-nowrap">{k.value}</span>
                  {k.suffix ? (
                    <span className="text-xs text-[var(--pg-text-muted)] tabular-nums">{k.suffix}</span>
                  ) : null}
                </span>
              </button>
            ))}
            <div className="hidden sm:block lg:hidden bg-[var(--pg-canvas)]" aria-hidden="true" />
          </section>

          {/* Alert trend chart — borderless on canvas with Line/Bar toggle + series picker */}
          <section className="mt-5 min-w-0">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="min-w-0">
                <h2 className="text-base leading-6 font-medium text-[var(--pg-text)]">{t('overview.chart.title')}</h2>
                <p className="text-xs leading-4 text-[var(--pg-text-muted)] mt-0.5 tabular-nums">
                  {t('overview.chart.subtitle')}
                </p>
              </div>
              <div className="flex items-center gap-2">
                <Segmented
                  value={chartMode}
                  onChange={setChartMode}
                  options={[
                    { value: 'line', label: t('overview.chart.line') },
                    { value: 'bar', label: t('overview.chart.bar') },
                  ]}
                />
                <DropdownMenu
                  widthClass="w-60"
                  items={[
                    {
                      id: 'flow',
                      label: t('overview.chart.seriesFlow'),
                      icon: (
                        <SeriesDots
                          colors={['var(--pg-chart-1)', 'var(--pg-chart-2)']}
                          active={chartSeries === 'flow'}
                        />
                      ),
                      onClick: () => setChartSeries('flow'),
                    },
                    {
                      id: 'level',
                      label: t('overview.chart.seriesLevel'),
                      icon: (
                        <SeriesDots
                          colors={['var(--pg-chart-1)', 'var(--pg-chart-4)']}
                          active={chartSeries === 'level'}
                        />
                      ),
                      onClick: () => setChartSeries('level'),
                    },
                  ]}
                  trigger={({ open, toggle }) => (
                    <Button
                      variant="secondary"
                      size="md"
                      iconRight={<ChevronDown className="w-3.5 h-3.5 opacity-70" />}
                      aria-expanded={open}
                      aria-haspopup="menu"
                      onClick={toggle}
                    >
                      {chartSeries === 'flow' ? t('overview.chart.seriesFlow') : t('overview.chart.seriesLevel')}
                    </Button>
                  )}
                />
              </div>
            </div>
            <div className="mt-3">
              <OverviewTrendChart
                bucketStarts={trend.starts}
                bucketSec={BUCKET_SEC}
                series={trendSeries}
                mode={chartMode}
                height={236}
                emptyLabel={t('overview.chart.empty')}
              />
            </div>
          </section>

          {/* Latest incidents — "Latest conversations" analogue */}
          <section className="mt-6 border-t border-[var(--pg-border-subtle)] pt-5 min-w-0">
            <div className="flex flex-wrap items-start justify-between gap-2">
              <div className="min-w-0">
                <h2 className="text-base leading-6 font-medium text-[var(--pg-text)]">{t('overview.events.title')}</h2>
                <p className="text-xs leading-4 text-[var(--pg-text-muted)] mt-0.5 tabular-nums">
                  {t('overview.events.subtitle', {
                    active: activeIncidents.length,
                    resolved: resolved24hCount,
                  })}
                </p>
              </div>
              <button
                type="button"
                onClick={() => onNavigateTab('incidents')}
                className="inline-flex items-center gap-1 text-sm text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] py-0.5 rounded-[4px] transition-colors duration-150 outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)] whitespace-nowrap"
              >
                {t('overview.events.viewAll')} <ArrowRight className="w-3.5 h-3.5" />
              </button>
            </div>

            {latestSix.length === 0 ? (
              <div className="py-8 text-center text-xs text-[var(--pg-text-muted)]">{t('overview.recent.empty')}</div>
            ) : (
              <div className="mt-3 divide-y divide-[var(--pg-border-subtle)]">
                {latestSix.map((inc) => {
                  const isNet = inc.entity_type === 'host' && networkDeviceIds.has(inc.entity_id);
                  const loc = localizeIncidentText(inc, locale, isNet);
                  const isResolved = inc.status === 'resolved';
                  const bullet = isResolved
                    ? 'bg-[var(--pg-text-muted)]'
                    : inc.severity === 'critical'
                      ? 'bg-[var(--pg-danger-solid)]'
                      : 'bg-[var(--pg-warn-solid)]';
                  return (
                    <button
                      key={inc.id}
                      type="button"
                      onClick={() => onSelectIncident(inc.id)}
                      className="w-full text-left grid grid-cols-[auto_minmax(0,1fr)_auto] sm:grid-cols-[auto_minmax(0,230px)_minmax(0,1fr)_auto] items-center gap-x-3 px-2 py-3 rounded-[6px] hover:bg-[var(--pg-surface-hover)] transition-colors duration-150 outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--pg-focus-ring)]"
                    >
                      <span className={`w-2 h-2 rounded-[2px] shrink-0 ${bullet}`} />
                      <span
                        className={`text-sm leading-5 truncate ${
                          isResolved
                            ? 'font-normal text-[var(--pg-text-secondary)]'
                            : 'font-medium text-[var(--pg-text)]'
                        }`}
                      >
                        {loc.title}
                      </span>
                      <span className="hidden sm:block text-sm leading-5 text-[var(--pg-text-muted)] truncate">
                        {entityTypeLabel(isNet ? 'network' : inc.entity_type)} · {inc.entity_name}
                        {isResolved && inc.mttr_sec !== undefined ? ` · ${formatDurationSec(inc.mttr_sec)}` : ''}
                      </span>
                      <span className="text-sm leading-5 text-[var(--pg-text-muted)] tabular-nums whitespace-nowrap text-right">
                        {formatRelativeTime(inc.triggered_at)}
                      </span>
                    </button>
                  );
                })}
              </div>
            )}
          </section>
        </div>

        {/* ③ Rail: Operational health gauge + Resources (AgentMail Delivery health / Resources analogues) */}
        <aside className="min-w-0 xl:border-l xl:border-[var(--pg-border-subtle)] xl:pl-6">
          <section>
            <h2 className="text-base leading-6 font-medium text-[var(--pg-text)]">{t('overview.health.title')}</h2>
            <div className="mt-3 flex flex-col items-center">
              <HealthGauge pct={onlineRatio} icon={<HeartPulse className="w-[18px] h-[18px]" strokeWidth={1.6} />} />
              <div className="text-sm leading-5 text-[var(--pg-text-muted)] mt-2">{t('overview.health.rate')}</div>
              <div className="pg-kpi-num text-[var(--pg-text)] mt-0.5">{onlinePctLabel}</div>
            </div>
            <div className="mt-4 grid grid-cols-3 border-y border-[var(--pg-border-subtle)] divide-x divide-[var(--pg-border-subtle)]">
              {[
                { label: t('overview.health.online'), value: onlineNodes },
                { label: t('overview.health.offline'), value: offlineNodes },
                { label: t('overview.health.activeAlerts'), value: incidentSummary.active_total },
              ].map((s) => (
                <div key={s.label} className="py-2.5 px-1 text-center min-w-0">
                  <div className="text-xs leading-4 text-[var(--pg-text-muted)] truncate">{s.label}</div>
                  <div className="text-[18px] leading-7 font-medium tabular-nums text-[var(--pg-text)] mt-0.5">
                    {s.value}
                  </div>
                </div>
              ))}
            </div>
            <button
              type="button"
              onClick={() => onNavigateTab('hosts')}
              className="mt-2 w-full py-1.5 inline-flex items-center justify-center gap-1.5 text-sm text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] transition-colors duration-150 rounded-[6px] outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)]"
            >
              {t('overview.health.viewDetails')} <ArrowRight className="w-3.5 h-3.5" />
            </button>
          </section>

          <section className="mt-5 border-t border-[var(--pg-border-subtle)] pt-5">
            <div className="flex items-center justify-between">
              <h2 className="text-base leading-6 font-medium text-[var(--pg-text)]">{t('overview.res.title')}</h2>
              <HardDrive className="w-4 h-4 text-[var(--pg-text-muted)]" />
            </div>

            {resAlert && (
              <div
                className={`mt-3 rounded-[8px] border px-3 py-2 text-xs leading-5 flex items-start gap-2 ${
                  resAlert.tone === 'danger'
                    ? 'bg-[var(--pg-danger-soft)] border-[var(--pg-danger-border)] text-[var(--pg-danger)]'
                    : 'bg-[var(--pg-warn-soft)] border-[var(--pg-warn-border)] text-[var(--pg-warn)]'
                }`}
              >
                <AlertCircle className="w-3.5 h-3.5 mt-[3px] shrink-0" />
                <div className="min-w-0">
                  {resAlert.text}{' '}
                  <button
                    type="button"
                    onClick={() => onNavigateTab('incidents')}
                    className="font-medium underline underline-offset-[3px] hover:opacity-80 rounded-[2px] outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)]"
                  >
                    {t('overview.res.alertLink')} →
                  </button>
                </div>
              </div>
            )}

            <div className="mt-4">
              <div className="flex items-end justify-between gap-2">
                <div className="min-w-0">
                  <div className="text-xs leading-4 text-[var(--pg-text-muted)]">{t('overview.res.containers')}</div>
                  <div className="pg-kpi-num text-[var(--pg-text)] mt-1">{ctTotal > 0 ? ctRun : '—'}</div>
                </div>
                {ctTotal > 0 && (
                  <span className="text-xs tabular-nums text-[var(--pg-text-muted)] bg-[var(--pg-surface-elevated)] rounded-[4px] px-1.5 py-0.5 mb-1">
                    {ctRun} / {ctTotal}
                  </span>
                )}
              </div>
              {ctTotal > 0 ? (
                <div className="mt-2 flex gap-1" aria-hidden="true">
                  {Array.from({ length: ctBlocks }, (_, i) => (
                    <span
                      key={i}
                      className="h-7 flex-1 rounded-[4px] transition-colors duration-150"
                      style={{
                        backgroundColor:
                          i < ctFilled ? 'var(--pg-block)' : 'var(--pg-block-empty)',
                      }}
                    />
                  ))}
                </div>
              ) : (
                <div className="text-xs text-[var(--pg-text-muted)] mt-2">{t('overview.res.containersEmpty')}</div>
              )}
            </div>

            <div className="mt-4 space-y-2 text-xs tabular-nums">
              <div className="flex items-center justify-between gap-2">
                <span className="text-[var(--pg-text-muted)]">{t('overview.res.conntrack')}</span>
                <span className="font-medium text-[var(--pg-text)]">
                  {netStats.ctLimit > 0
                    ? `${netStats.ctEntries.toLocaleString()} / ${netStats.ctLimit.toLocaleString()}`
                    : '—'}
                </span>
              </div>
              {netStats.ctTop && netStats.ctTop.entries > 0 && (
                <button
                  type="button"
                  onClick={() => netStats.ctGatewayId && onSelectNetwork(netStats.ctGatewayId)}
                  className="w-full flex items-center justify-between gap-2 text-left rounded-[4px] hover:text-[var(--pg-text)] outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)]"
                  title={t('overview.res.connTop')}
                >
                  <span className="text-[var(--pg-text-muted)] whitespace-nowrap">
                    {t('overview.res.connTop')}
                  </span>
                  <span className="font-medium text-[var(--pg-text)] whitespace-nowrap truncate">
                    {netStats.ctTop.name || netStats.ctTop.ip || '—'} ·{' '}
                    {netStats.ctTop.entries.toLocaleString()}
                  </span>
                </button>
              )}
              <div className="flex items-center justify-between gap-2">
                <span className="text-[var(--pg-text-muted)]">{t('overview.res.cert')}</span>
                <span
                  className={`font-medium ${
                    nearestTlsDays !== null && nearestTlsDays <= 14
                      ? 'text-[var(--pg-warn)]'
                      : 'text-[var(--pg-text)]'
                  }`}
                >
                  {nearestTlsDays !== null ? t('overview.res.certValue', { days: nearestTlsDays }) : '—'}
                </span>
              </div>
            </div>

            <button
              type="button"
              onClick={() => onNavigateTab('hosts')}
              className="mt-3 inline-flex items-center gap-1 text-sm text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] py-0.5 rounded-[4px] transition-colors duration-150 outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)]"
            >
              {t('overview.res.review')} <ArrowRight className="w-3.5 h-3.5" />
            </button>
          </section>
        </aside>
      </div>

      {/* ④ Request-Path Topology */}
      <section className="pg-card rounded-2xl p-4 sm:p-5 flex flex-col min-w-0">
        <div className="flex flex-wrap items-center justify-between gap-2 mb-3">
          <div className="min-w-0">
            <h2 className="text-base leading-6 font-medium text-[var(--pg-text)]">{t('overview.topo.title')}</h2>
            <p className="text-xs text-[var(--pg-text-muted)] mt-0.5">{t('overview.topo.subtitle')}</p>
          </div>
          <div className="flex items-center gap-3 text-[11px] text-[var(--pg-text-muted)] whitespace-nowrap">
            <span className="inline-flex items-center gap-1.5">
              <span className="w-2 h-2 rounded-full bg-[var(--pg-ok-solid)]" />
              {t('status.healthy')}
            </span>
            <span className="inline-flex items-center gap-1.5">
              <span className="w-2 h-2 rounded-full bg-[var(--pg-warn-solid)]" />
              {t('status.warning')}
            </span>
            <span className="inline-flex items-center gap-1.5">
              <span className="w-2 h-2 rounded-full bg-[var(--pg-danger-solid)]" />
              {t('overview.topo.offline')}
            </span>
          </div>
        </div>

        <div className="flex-1 flex items-center">
          {loading && totalNodes === 0 ? (
            <div className="w-full py-12 text-center text-xs text-[var(--pg-text-muted)]">
              {t('app.connecting')}
            </div>
          ) : (
            <div className="w-full max-w-[900px] mx-auto">
              <TopologyStrip
                networkDevices={networkDevices}
                serverHosts={serverHosts}
                monitors={monitors}
                activeIncidents={activeIncidents}
                onSelectHost={onSelectHost}
                onSelectNetwork={onSelectNetwork}
                onSelectMonitor={onSelectMonitor}
                onNavigateTab={onNavigateTab}
                onAddMonitor={onAddMonitor}
              />
            </div>
          )}
        </div>
      </section>

      {/* ⑤ Three-layer health strip — flat, hairline-divided like the KPI band above */}
      <section className="grid grid-cols-1 md:grid-cols-3 border-y border-[var(--pg-border-subtle)] divide-y md:divide-y-0 md:divide-x divide-[var(--pg-border-subtle)]">
        {layerCols.map((col) => (
          <button
            key={col.id}
            type="button"
            onClick={col.onClick}
            className="group text-left px-4 py-4 md:px-5 md:first:pl-0 md:last:pr-0 flex flex-col gap-3 min-w-0 transition-colors duration-150 hover:bg-[var(--pg-surface-hover)] outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--pg-focus-ring)]"
          >
            <span className="flex items-center gap-2.5 min-w-0">
              <span className="w-7 h-7 rounded-[6px] bg-[var(--pg-accent-soft)] text-[var(--pg-accent)] flex items-center justify-center shrink-0">
                {col.icon}
              </span>
              <span className="min-w-0 flex-1">
                <span className="block text-sm leading-5 font-medium text-[var(--pg-text)] whitespace-nowrap truncate">
                  {col.title}
                </span>
                <span className="block text-xs leading-4 text-[var(--pg-text-muted)] tabular-nums mt-0.5 whitespace-nowrap truncate">
                  {col.sub}
                </span>
              </span>
              <ChevronRight className="w-4 h-4 text-[var(--pg-text-muted)] group-hover:text-[var(--pg-text)] shrink-0 transition-colors duration-150" />
            </span>
            <span className="block space-y-1.5 text-xs leading-4 tabular-nums">
              {col.rows.map((r) => (
                <span key={r.label} className="flex items-center justify-between gap-3 min-w-0">
                  <span className="text-[var(--pg-text-muted)] whitespace-nowrap shrink-0">{r.label}</span>
                  <span className={`font-medium text-right whitespace-nowrap truncate ${r.tone ?? 'text-[var(--pg-text)]'}`}>
                    {r.value}
                  </span>
                </span>
              ))}
            </span>
          </button>
        ))}
      </section>

      {/* ⑥ 24-Hour Status Timeline — flat on canvas, hairline-separated rows */}
      <section className="min-w-0">
        <div className="mb-3">
          <h2 className="text-base leading-6 font-medium text-[var(--pg-text)]">{t('overview.timeline.title')}</h2>
          <p className="text-xs leading-4 text-[var(--pg-text-muted)] mt-0.5">{t('overview.timeline.subtitle')}</p>
        </div>

        {timelineRows.length === 0 ? (
          <div className="py-10 text-center text-xs text-[var(--pg-text-muted)]">
            {t('overview.timeline.empty')}
          </div>
        ) : (
          <>
            <div className="divide-y divide-[var(--pg-border-subtle)]">
              {timelineRows.map((row) => (
                <div key={`${row.kind}-${row.id}`} className="py-3 space-y-2">
                  <div className="flex items-center justify-between gap-2 text-xs">
                    <button
                      type="button"
                      onClick={row.onClick}
                      className="flex items-center gap-2 min-w-0 text-[var(--pg-text)] hover:text-[var(--pg-accent)] transition-colors duration-150 font-medium outline-none rounded-[4px] focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)]"
                    >
                      {row.kind === 'network' ? (
                        <Router className="w-3.5 h-3.5 text-[var(--pg-text-muted)] shrink-0" />
                      ) : row.kind === 'probe' ? (
                        <Globe className="w-3.5 h-3.5 text-[var(--pg-text-muted)] shrink-0" />
                      ) : (
                        <Server className="w-3.5 h-3.5 text-[var(--pg-text-muted)] shrink-0" />
                      )}
                      <span className="truncate">{row.name}</span>
                    </button>
                    <span
                      className={`text-[11px] tabular-nums whitespace-nowrap shrink-0 ${
                        row.alertCount24h > 0
                          ? 'text-[var(--pg-warn)] font-medium'
                          : row.paused
                            ? 'text-[var(--pg-text-muted)]'
                            : 'text-[var(--pg-ok)]'
                      }`}
                    >
                      {row.alertCount24h > 0
                        ? row.alertCount24h === 1
                          ? t('overview.timeline.alertOne')
                          : t('overview.timeline.alerts', { n: row.alertCount24h })
                        : row.paused
                          ? t('overview.timeline.paused')
                          : t('overview.timeline.normal')}
                    </span>
                  </div>
                  <div className="grid grid-cols-[repeat(48,minmax(0,1fr))] gap-[2px]">
                    {row.buckets.map((b) => (
                      <div
                        key={b.idx}
                        title={b.tooltip}
                        className={`h-4 rounded-[2.5px] transition-opacity duration-150 hover:opacity-80 ${
                          b.state === 'critical'
                            ? 'bg-[var(--pg-danger-solid)]'
                            : b.state === 'warn'
                              ? 'bg-[var(--pg-warn-solid)]'
                              : b.state === 'paused'
                                ? 'bg-[var(--pg-border)]/70'
                                : 'bg-[var(--pg-ok-solid)]/70'
                        }`}
                      />
                    ))}
                  </div>
                </div>
              ))}
            </div>

            {/* Time scale axis */}
            <div className="pt-2 flex items-center justify-between text-[10.5px] font-mono text-[var(--pg-text-muted)] tabular-nums">
              <span>-24h</span>
              <span>-18h</span>
              <span>-12h</span>
              <span>-6h</span>
              <span>{t('overview.timeline.now')}</span>
            </div>
          </>
        )}
      </section>
    </div>
  );
}

function SeriesDots({ colors, active }: { colors: string[]; active: boolean }) {
  return (
    <span className={`inline-flex items-center gap-1 ${active ? '' : 'opacity-55'}`}>
      {colors.map((c) => (
        <span key={c} className="w-2 h-2 rounded-[2px]" style={{ backgroundColor: c }} />
      ))}
    </span>
  );
}
