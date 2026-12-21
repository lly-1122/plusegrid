import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  AlertTriangle,
  ArrowRight,
  CheckCircle2,
  ChevronRight,
  Globe,
  Info,
  Router,
  Server,
  ShieldAlert,
} from 'lucide-react';
import { api, formatBytesRate, formatClock } from '../api/client';
import { TopologyStrip } from '../components/TopologyStrip';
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
  onAddMonitor,
}: OverviewPageProps) {
  const { locale, t, formatRelativeTime, formatDurationSec, statusLabel, entityTypeLabel } = useI18n();
  const [recentIncidents, setRecentIncidents] = useState<Incident[]>([]);
  const [stoppedContainerNames, setStoppedContainerNames] = useState<Record<string, string[]>>({});
  const [nowSec, setNowSec] = useState(() => Math.floor(Date.now() / 1000));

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

  return (
    <div className="space-y-4">
      {/* ① Global Operational Posture Ribbon */}
      <section className="pg-card pg-hero rounded-2xl overflow-hidden">
        <div className="grid grid-cols-1 lg:grid-cols-12 divide-y lg:divide-y-0 lg:divide-x divide-[var(--pg-border-subtle)]">
          <div className="lg:col-span-8 px-5 py-4 flex items-center gap-3.5 min-w-0">
            <div
              className={`w-10 h-10 rounded-xl shrink-0 flex items-center justify-center ${
                bannerTone === 'critical'
                  ? 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)]'
                  : bannerTone === 'warning'
                    ? 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)]'
                    : bannerTone === 'empty'
                      ? 'bg-[var(--pg-surface-elevated)] text-[var(--pg-text-muted)]'
                      : 'bg-[var(--pg-ok-soft)] text-[var(--pg-ok)]'
              }`}
            >
              {bannerTone === 'critical' ? (
                <ShieldAlert className="w-5 h-5" />
              ) : bannerTone === 'warning' ? (
                <AlertTriangle className="w-5 h-5" />
              ) : (
                <CheckCircle2 className="w-5 h-5" />
              )}
            </div>
            <div className="min-w-0 flex-1">
              <div className="text-[15.5px] font-semibold tracking-tight text-[var(--pg-text)] leading-snug">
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
              <div className="text-xs text-[var(--pg-text-secondary)] mt-0.5 tabular-nums">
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
                        className={`inline-flex items-center gap-1.5 px-2 py-0.5 rounded-md text-[11px] font-medium transition-colors duration-150 max-w-full ${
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

          <div className="lg:col-span-4 grid grid-cols-2 divide-x divide-[var(--pg-border-subtle)]">
            <button
              type="button"
              onClick={() => onNavigateTab('incidents')}
              className="px-5 py-4 text-left hover:bg-[var(--pg-surface-hover)]/45 transition-colors duration-150"
            >
              <div className="text-[11px] font-medium text-[var(--pg-text-muted)]">
                {t('overview.banner.triggered24h')}
              </div>
              <div className="text-2xl font-semibold tracking-tight tabular-nums text-[var(--pg-text)] mt-1 leading-tight">
                {incidentSummary.triggered_24h}
              </div>
            </button>
            <button
              type="button"
              onClick={() => onNavigateTab('incidents')}
              className="px-5 py-4 text-left hover:bg-[var(--pg-surface-hover)]/45 transition-colors duration-150"
            >
              <div className="text-[11px] font-medium text-[var(--pg-text-muted)]">
                {t('overview.banner.mttr24h')}
              </div>
              <div className="text-2xl font-semibold tracking-tight tabular-nums text-[var(--pg-text)] mt-1 leading-tight">
                {incidentSummary.avg_mttr_24h_sec > 0 ? formatDurationSec(incidentSummary.avg_mttr_24h_sec) : '—'}
              </div>
            </button>
          </div>
        </div>
      </section>

      {/* ② Request-Path Topology (Left) + ③ Needs Attention (Right) */}
      <section className="grid grid-cols-1 lg:grid-cols-12 gap-4">
        {/* Topology */}
        <div className="lg:col-span-8 pg-card rounded-2xl p-4 sm:p-5 flex flex-col min-w-0">
          <div className="flex flex-wrap items-center justify-between gap-2 mb-3">
            <div className="min-w-0">
              <h2 className="text-sm font-semibold text-[var(--pg-text)]">{t('overview.topo.title')}</h2>
              <p className="text-[11.5px] text-[var(--pg-text-muted)] mt-0.5">{t('overview.topo.subtitle')}</p>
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
            )}
          </div>
        </div>

        {/* Needs Attention */}
        <div className="lg:col-span-4 pg-card rounded-2xl overflow-hidden flex flex-col min-w-0">
          <div className="px-5 py-3.5 border-b border-[var(--pg-border-subtle)] flex items-center justify-between gap-2">
            <h2 className="text-sm font-semibold text-[var(--pg-text)]">{t('overview.attention.title')}</h2>
            <span
              className={`text-[11px] font-mono font-semibold px-2 py-0.5 rounded-full tabular-nums ${
                attentionItems.some((i) => i.level === 'critical')
                  ? 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)]'
                  : attentionItems.some((i) => i.level === 'warning')
                    ? 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)]'
                    : 'bg-[var(--pg-surface-elevated)] text-[var(--pg-text-muted)]'
              }`}
            >
              {attentionItems.length}
            </span>
          </div>

          {attentionItems.length === 0 ? (
            <div className="flex-1 px-5 py-10 flex flex-col items-center justify-center text-center">
              <div className="w-9 h-9 rounded-xl bg-[var(--pg-ok-soft)] text-[var(--pg-ok)] flex items-center justify-center mb-2.5">
                <CheckCircle2 className="w-4.5 h-4.5" />
              </div>
              <div className="text-xs font-medium text-[var(--pg-text)]">{t('overview.attention.clearTitle')}</div>
              <p className="text-[11.5px] text-[var(--pg-text-muted)] mt-1 max-w-[260px]">
                {t('overview.attention.clearDesc')}
              </p>
            </div>
          ) : (
            <div className="divide-y divide-[var(--pg-border-subtle)] overflow-y-auto max-h-[268px]">
              {attentionItems.slice(0, 6).map((item) => (
                <button
                  key={item.id}
                  type="button"
                  onClick={item.onClick}
                  className="w-full px-4 py-3 text-left hover:bg-[var(--pg-surface-hover)] flex items-start gap-3 transition-colors duration-150 group"
                >
                  <span
                    className={`mt-0.5 w-6 h-6 rounded-lg shrink-0 flex items-center justify-center ${
                      item.level === 'critical'
                        ? 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)]'
                        : item.level === 'warning'
                          ? 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)]'
                          : 'bg-[var(--pg-surface-elevated)] text-[var(--pg-text-muted)]'
                    }`}
                  >
                    {item.level === 'critical' ? (
                      <ShieldAlert className="w-3.5 h-3.5" />
                    ) : item.level === 'warning' ? (
                      <AlertTriangle className="w-3.5 h-3.5" />
                    ) : (
                      <Info className="w-3.5 h-3.5" />
                    )}
                  </span>
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-1.5 min-w-0">
                      <span
                        className={`text-[10px] font-medium px-1.5 py-0.5 rounded shrink-0 whitespace-nowrap ${
                          item.level === 'critical'
                            ? 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)]'
                            : item.level === 'warning'
                              ? 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)]'
                              : 'bg-[var(--pg-surface-elevated)] text-[var(--pg-text-secondary)]'
                        }`}
                      >
                        {item.badge}
                      </span>
                      <span className="text-xs font-medium text-[var(--pg-text)] truncate">{item.title}</span>
                    </div>
                    <div className="text-[11.5px] text-[var(--pg-text-secondary)] truncate mt-0.5">{item.desc}</div>
                  </div>
                  <ChevronRight className="w-3.5 h-3.5 text-[var(--pg-text-muted)] group-hover:text-[var(--pg-text)] shrink-0 mt-1 transition-colors" />
                </button>
              ))}
            </div>
          )}
        </div>
      </section>

      {/* ④ Three-Layer Health Cards: Network / Compute / Service */}
      <section className="grid grid-cols-1 md:grid-cols-3 gap-4">
        {/* Network Layer */}
        <button
          type="button"
          onClick={() => onNavigateTab('network')}
          className="pg-card pg-card-hover rounded-2xl p-4 sm:p-5 text-left flex flex-col justify-between gap-4 group"
        >
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-2.5 min-w-0">
              <div className="w-8 h-8 rounded-xl bg-[var(--pg-accent-soft)] text-[var(--pg-accent)] flex items-center justify-center shrink-0">
                <Router className="w-4 h-4" />
              </div>
              <div className="min-w-0">
                <div className="text-sm font-semibold text-[var(--pg-text)]">{t('overview.layer.network')}</div>
                <div className="text-[11px] text-[var(--pg-text-muted)] tabular-nums">
                  {t('overview.layer.online', { online: netStats.online, total: netStats.total })}
                </div>
              </div>
            </div>
            <ChevronRight className="w-4 h-4 text-[var(--pg-text-muted)] group-hover:text-[var(--pg-text)] transition-colors" />
          </div>

          <div className="space-y-2 text-xs tabular-nums">
            <div className="flex items-center justify-between gap-2">
              <span className="text-[var(--pg-text-muted)] whitespace-nowrap shrink-0">{t('overview.layer.throughput')}</span>
              <span className="font-mono font-medium text-[var(--pg-text)] whitespace-nowrap">
                ↓{formatBytesRate(netStats.gwRx)} · ↑{formatBytesRate(netStats.gwTx)}
              </span>
            </div>
            <div className="flex items-center justify-between gap-2">
              <span className="text-[var(--pg-text-muted)] whitespace-nowrap shrink-0">{t('overview.layer.conntrack')}</span>
              <span className="font-mono font-medium text-[var(--pg-text)] whitespace-nowrap">
                {netStats.ctLimit > 0
                  ? `${netStats.ctEntries.toLocaleString()} / ${netStats.ctLimit.toLocaleString()}`
                  : '—'}
              </span>
            </div>
            <div className="flex items-center justify-between gap-2">
              <span className="text-[var(--pg-text-muted)] whitespace-nowrap shrink-0">{t('overview.layer.guardWifi')}</span>
              <span className="font-medium text-[var(--pg-text)] whitespace-nowrap truncate">
                {netStats.guardTotal > 0 ? (
                  <span className={netStats.guardOk === netStats.guardTotal ? 'text-[var(--pg-ok)]' : 'text-[var(--pg-danger)]'}>
                    {t('overview.layer.guardSummary', { ok: netStats.guardOk, total: netStats.guardTotal })}
                  </span>
                ) : null}
                {netStats.guardTotal > 0 && netStats.hasWifi ? ' · ' : ''}
                {netStats.hasWifi ? t('overview.layer.wifiClients', { n: netStats.wifiClients }) : netStats.guardTotal === 0 ? '—' : ''}
              </span>
            </div>
          </div>
        </button>

        {/* Compute Layer */}
        <button
          type="button"
          onClick={() => onNavigateTab('hosts')}
          className="pg-card pg-card-hover rounded-2xl p-4 sm:p-5 text-left flex flex-col justify-between gap-4 group"
        >
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-2.5 min-w-0">
              <div className="w-8 h-8 rounded-xl bg-[var(--pg-accent-soft)] text-[var(--pg-accent)] flex items-center justify-center shrink-0">
                <Server className="w-4 h-4" />
              </div>
              <div className="min-w-0">
                <div className="text-sm font-semibold text-[var(--pg-text)]">{t('overview.layer.compute')}</div>
                <div className="text-[11px] text-[var(--pg-text-muted)] tabular-nums">
                  {t('overview.layer.online', { online: serverSummary.online, total: serverSummary.total })}
                </div>
              </div>
            </div>
            <ChevronRight className="w-4 h-4 text-[var(--pg-text-muted)] group-hover:text-[var(--pg-text)] transition-colors" />
          </div>

          <div className="space-y-2 text-xs tabular-nums">
            <div className="flex items-center justify-between gap-2">
              <span className="text-[var(--pg-text-muted)]">{t('overview.layer.avgCpu')}</span>
              <span className="font-mono font-medium text-[var(--pg-text)]">
                {serverSummary.online > 0 ? `${serverSummary.avg_cpu.toFixed(1)}%` : '—'}
              </span>
            </div>
            <div className="flex items-center justify-between gap-2">
              <span className="text-[var(--pg-text-muted)]">{t('overview.layer.avgMem')}</span>
              <span className="font-mono font-medium text-[var(--pg-text)]">
                {serverSummary.online > 0 ? `${serverSummary.avg_mem.toFixed(1)}%` : '—'}
              </span>
            </div>
            <div className="flex items-center justify-between gap-2">
              <span className="text-[var(--pg-text-muted)]">{t('overview.layer.containers')}</span>
              <span
                className={`font-mono font-medium ${
                  serverSummary.containers_total > serverSummary.containers_running
                    ? 'text-[var(--pg-warn)]'
                    : 'text-[var(--pg-text)]'
                }`}
              >
                {serverSummary.containers_total > 0
                  ? t('overview.layer.ctRunning', {
                      run: serverSummary.containers_running,
                      total: serverSummary.containers_total,
                    })
                  : '—'}
              </span>
            </div>
          </div>
        </button>

        {/* Service Layer */}
        <button
          type="button"
          onClick={() => onNavigateTab('monitors')}
          className="pg-card pg-card-hover rounded-2xl p-4 sm:p-5 text-left flex flex-col justify-between gap-4 group"
        >
          <div className="flex items-center justify-between gap-2">
            <div className="flex items-center gap-2.5 min-w-0">
              <div className="w-8 h-8 rounded-xl bg-[var(--pg-accent-soft)] text-[var(--pg-accent)] flex items-center justify-center shrink-0">
                <Globe className="w-4 h-4" />
              </div>
              <div className="min-w-0">
                <div className="text-sm font-semibold text-[var(--pg-text)]">{t('overview.layer.service')}</div>
                <div className="text-[11px] text-[var(--pg-text-muted)] tabular-nums">
                  {monitorSummary.paused === monitorSummary.total && monitorSummary.total > 0
                    ? t('overview.layer.pausedNote', { n: monitorSummary.paused })
                    : `${monitorSummary.up}/${monitorSummary.total} ${t('status.up')}`}
                </div>
              </div>
            </div>
            <ChevronRight className="w-4 h-4 text-[var(--pg-text-muted)] group-hover:text-[var(--pg-text)] transition-colors" />
          </div>

          <div className="space-y-2 text-xs tabular-nums">
            <div className="flex items-center justify-between gap-2">
              <span className="text-[var(--pg-text-muted)]">{t('overview.layer.uptime24h')}</span>
              <span className="font-mono font-medium text-[var(--pg-text)]">
                {monitorSummary.total > 0 && monitorSummary.paused < monitorSummary.total
                  ? `${monitorSummary.uptime_24h.toFixed(2)}%`
                  : '—'}
              </span>
            </div>
            <div className="flex items-center justify-between gap-2">
              <span className="text-[var(--pg-text-muted)]">{t('overview.layer.avgLatency')}</span>
              <span className="font-mono font-medium text-[var(--pg-text)]">
                {monitorSummary.avg_latency_ms > 0 ? `${Math.round(monitorSummary.avg_latency_ms)} ms` : '—'}
              </span>
            </div>
            <div className="flex items-center justify-between gap-2">
              <span className="text-[var(--pg-text-muted)]">{t('overview.layer.nearestTls')}</span>
              <span
                className={`font-mono font-medium ${
                  nearestTlsDays !== null && nearestTlsDays <= 14
                    ? 'text-[var(--pg-warn)]'
                    : 'text-[var(--pg-text)]'
                }`}
              >
                {nearestTlsDays !== null ? t('overview.layer.tlsDays', { days: nearestTlsDays }) : '—'}
              </span>
            </div>
          </div>
        </button>
      </section>

      {/* ⑤ 24-Hour Status Timeline + Recent Events */}
      <section className="grid grid-cols-1 lg:grid-cols-12 gap-4">
        {/* 24h Correlated Status Timeline */}
        <div className="lg:col-span-7 pg-card rounded-2xl p-4 sm:p-5 min-w-0">
          <div className="flex flex-wrap items-center justify-between gap-2 mb-4">
            <div>
              <h2 className="text-sm font-semibold text-[var(--pg-text)]">{t('overview.timeline.title')}</h2>
              <p className="text-[11.5px] text-[var(--pg-text-muted)] mt-0.5">{t('overview.timeline.subtitle')}</p>
            </div>
          </div>

          {timelineRows.length === 0 ? (
            <div className="py-10 text-center text-xs text-[var(--pg-text-muted)]">
              {t('overview.timeline.empty')}
            </div>
          ) : (
            <div className="space-y-3">
              {timelineRows.map((row) => (
                <div key={`${row.kind}-${row.id}`} className="space-y-1.5">
                  <div className="flex items-center justify-between gap-2 text-xs">
                    <button
                      type="button"
                      onClick={row.onClick}
                      className="flex items-center gap-2 min-w-0 text-[var(--pg-text)] hover:text-[var(--pg-accent)] transition-colors duration-150 font-medium"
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

              {/* Time scale axis */}
              <div className="pt-1 flex items-center justify-between text-[10.5px] font-mono text-[var(--pg-text-muted)] tabular-nums">
                <span>-24h</span>
                <span>-18h</span>
                <span>-12h</span>
                <span>-6h</span>
                <span>{t('overview.timeline.now')}</span>
              </div>
            </div>
          )}
        </div>

        {/* Recent Events */}
        <div className="lg:col-span-5 pg-card rounded-2xl overflow-hidden flex flex-col min-w-0">
          <div className="px-5 py-3.5 border-b border-[var(--pg-border-subtle)] flex items-center justify-between gap-2">
            <h2 className="text-sm font-semibold text-[var(--pg-text)]">{t('overview.recent.title')}</h2>
            <button
              type="button"
              onClick={() => onNavigateTab('incidents')}
              className="text-xs text-[var(--pg-accent)] hover:underline inline-flex items-center gap-1 whitespace-nowrap"
            >
              {t('overview.recent.viewAll')} <ArrowRight className="w-3 h-3" />
            </button>
          </div>

          {latestSix.length === 0 ? (
            <div className="flex-1 px-5 py-10 text-center text-xs text-[var(--pg-text-muted)] flex items-center justify-center">
              {t('overview.recent.empty')}
            </div>
          ) : (
            <div className="divide-y divide-[var(--pg-border-subtle)]">
              {latestSix.map((inc) => {
                const isNet = inc.entity_type === 'host' && networkDeviceIds.has(inc.entity_id);
                const loc = localizeIncidentText(inc, locale, isNet);
                const isResolved = inc.status === 'resolved';
                return (
                  <button
                    key={inc.id}
                    type="button"
                    onClick={() => onSelectIncident(inc.id)}
                    className="w-full px-4 py-2.5 text-left hover:bg-[var(--pg-surface-hover)] flex items-start gap-2.5 transition-colors duration-150"
                  >
                    <span
                      className={`mt-1.5 w-1.5 h-1.5 rounded-full shrink-0 ${
                        isResolved
                          ? 'bg-[var(--pg-ok-solid)]/65'
                          : inc.severity === 'critical'
                            ? 'bg-[var(--pg-danger-solid)]'
                            : 'bg-[var(--pg-warn-solid)]'
                      }`}
                    />
                    <div className="min-w-0 flex-1">
                      <div
                        className={`text-xs truncate leading-snug ${
                          isResolved ? 'text-[var(--pg-text-secondary)]' : 'font-medium text-[var(--pg-text)]'
                        }`}
                      >
                        {loc.title}
                      </div>
                      <div className="mt-0.5 flex items-center justify-between gap-2 text-[11px] text-[var(--pg-text-muted)] tabular-nums">
                        <span className="truncate">
                          {entityTypeLabel(isNet ? 'network' : inc.entity_type)} · {inc.entity_name}
                        </span>
                        <span className="shrink-0 whitespace-nowrap">
                          {isResolved && inc.mttr_sec !== undefined ? `${formatDurationSec(inc.mttr_sec)} · ` : ''}
                          {formatRelativeTime(inc.triggered_at)}
                        </span>
                      </div>
                    </div>
                  </button>
                );
              })}
            </div>
          )}
        </div>
      </section>
    </div>
  );
}
