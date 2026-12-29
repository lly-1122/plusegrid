import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Activity,
  AlertTriangle,
  Box,
  ChevronDown,
  ChevronRight,
  Clock,
  Cpu,
  HardDrive,
  RefreshCw,
  RotateCcw,
  Settings,
  Trash2,
} from 'lucide-react';
import { api, formatBytes, formatBytesRate, formatClock } from '../api/client';
import { HostSettingsModal } from '../components/HostSettingsModal';
import { MetricBar } from '../components/MetricBar';
import { QuickMuteMenu } from '../components/QuickMuteMenu';
import {
  RouterConntrackHostsCard,
  RouterDevicesTable,
  RouterGuardStrip,
  RouterWifiStationsTable,
} from '../components/RouterDetailPanels';
import { ChartSyncProvider, SyncChart } from '../components/SyncChart';
import {
  Button,
  ConfirmDialog,
  MoreMenu,
  PageHeader,
  SearchInput,
  Segmented,
} from '../components/ui';
import { useI18n } from '../i18n';
import { localizeIncidentText } from '../i18n/incidentText';
import type {
  ContainerMetric,
  HostMetricsResponse,
  HostOverview,
  Incident,
  PromCustomSeries,
  RouterConntrackRecord,
  RouterSnapshot,
  Silence,
  TimeRangePreset,
} from '../types/monitor';
import { isNetworkDeviceHost, isPromAppHost, isPromNodeHost } from '../utils/hostKind';

interface HostDetailPageProps {
  hostId: string;
  liveTick: number;
  activeIncidents: Incident[];
  activeSilences: Silence[];
  onBack: () => void;
  onSelectIncident: (id: string) => void;
  onHostChanged: () => void;
  onAlertsChanged: () => void;
}

const PRESETS: TimeRangePreset[] = ['15m', '1h', '6h', '24h', '7d', '30d'];
const HIDDEN_ROUTER_TAGS = new Set(['router', 'gateway', 'ap', 'prometheus', 'prom', 'openwrt']);

export function HostDetailPage({
  hostId,
  liveTick,
  activeIncidents,
  activeSilences,
  onBack,
  onSelectIncident,
  onHostChanged,
  onAlertsChanged,
}: HostDetailPageProps) {
  const { locale, t, formatRelativeTime, formatUptime, statusLabel } = useI18n();
  const [host, setHost] = useState<HostOverview | null>(null);
  const [containers, setContainers] = useState<ContainerMetric[]>([]);
  const [routerSnap, setRouterSnap] = useState<RouterSnapshot | null>(null);
  const [conntrackRecords, setConntrackRecords] = useState<RouterConntrackRecord[]>([]);
  const [scraping, setScraping] = useState(false);
  const [scrapeErr, setScrapeErr] = useState('');
  const [metrics, setMetrics] = useState<HostMetricsResponse | null>(null);
  const [range, setRange] = useState<TimeRangePreset>('1h');
  const [customWindow, setCustomWindow] = useState<{ from: number; to: number } | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState('');
  const [showSettings, setShowSettings] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [containerSearch, setContainerSearch] = useState('');
  const [containersAbnormalOnly, setContainersAbnormalOnly] = useState(false);

  const [selectedCid, setSelectedCid] = useState<string | null>(null);
  const [containerSeries, setContainerSeries] = useState<ContainerMetric[]>([]);
  const [loadingContainer, setLoadingContainer] = useState(false);

  const fetchAll = useCallback(async () => {
    try {
      const [detailRes, metricsRes] = await Promise.all([
        api.getHost(hostId),
        api.getHostMetrics(
          hostId,
          customWindow ? { from: customWindow.from, to: customWindow.to } : { range },
        ),
      ]);
      setHost(detailRes.host);
      setContainers(detailRes.containers ?? []);
      setRouterSnap(detailRes.router_snapshot ?? null);
      setConntrackRecords(detailRes.conntrack_records ?? []);
      setMetrics(metricsRes);
      setError('');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load host details');
    } finally {
      setLoading(false);
    }
  }, [hostId, range, customWindow]);

  useEffect(() => {
    fetchAll();
  }, [fetchAll, liveTick]);

  useEffect(() => {
    if (!selectedCid) {
      setContainerSeries([]);
      return;
    }
    let cancelled = false;
    setLoadingContainer(true);
    api
      .getContainerMetrics(
        hostId,
        selectedCid,
        customWindow ? { from: customWindow.from, to: customWindow.to } : { range },
      )
      .then((res) => {
        if (!cancelled) setContainerSeries(res.points ?? []);
      })
      .catch(() => {
        if (!cancelled) setContainerSeries([]);
      })
      .finally(() => {
        if (!cancelled) setLoadingContainer(false);
      });
    return () => {
      cancelled = true;
    };
  }, [hostId, selectedCid, range, customWindow, liveTick]);

  const filteredContainers = useMemo(() => {
    const q = containerSearch.trim().toLowerCase();
    return containers.filter((c) => {
      if (containersAbnormalOnly && c.state.toLowerCase() === 'running') return false;
      if (!q) return true;
      return (
        c.name.toLowerCase().includes(q) ||
        c.image.toLowerCase().includes(q) ||
        c.container_id.toLowerCase().includes(q)
      );
    });
  }, [containers, containerSearch, containersAbnormalOnly]);

  const isPromHost = host?.config.source_type === 'prometheus';
  const isPullAgent = host?.config.source_type === 'agent_pull';
  const isRouterHost = isNetworkDeviceHost(host);
  const isPromApp = isPromAppHost(host);
  const isPromNode = isPromNodeHost(host);
  const effectiveScrapeError = scrapeErr || routerSnap?.scrape_error || '';
  const routerPoints = metrics?.router_points ?? [];
  const customSeries: PromCustomSeries[] = metrics?.custom_series ?? [];
  const points = metrics?.points ?? [];
  const includeDate =
    customWindow != null
      ? customWindow.to - customWindow.from > 12 * 3600
      : range === '24h' || range === '7d' || range === '30d';

  const handleBrush = useCallback((fromTs: number, toTs: number) => {
    setCustomWindow({ from: fromTs, to: toTs });
  }, []);

  const chartData = useMemo(() => {
    const isAgg = metrics?.resolution !== 'raw';
    return {
      cpu: [
        {
          key: 'cpu',
          label: t('hostDetail.series.cpu'),
          color: 'var(--pg-chart-1)',
          fill: true,
          values: points.map((p) => ({ ts: p.ts, v: p.cpu_pct })),
        },
        ...(isAgg
          ? [
              {
                key: 'cpu_max',
                label: t('hostDetail.series.peak'),
                color: 'var(--pg-chart-3)',
                dashed: true,
                values: points.map((p) => ({ ts: p.ts, v: p.cpu_max ?? p.cpu_pct })),
              },
            ]
          : []),
      ],
      mem: [
        {
          key: 'mem',
          label: t('hostDetail.series.mem'),
          color: 'var(--pg-chart-2)',
          fill: true,
          values: points.map((p) => ({ ts: p.ts, v: p.mem_pct })),
        },
        {
          key: 'swap',
          label: t('hostDetail.series.swap'),
          color: 'var(--pg-chart-4)',
          dashed: true,
          values: points.map((p) => ({ ts: p.ts, v: p.swap_pct })),
        },
      ],
      net: [
        {
          key: 'rx',
          label: isRouterHost ? t('router.series.down') : t('hostDetail.series.rx'),
          color: 'var(--pg-chart-1)',
          fill: true,
          values: points.map((p) => ({ ts: p.ts, v: p.net_rx_bps })),
        },
        {
          key: 'tx',
          label: isRouterHost ? t('router.series.up') : t('hostDetail.series.tx'),
          color: 'var(--pg-chart-2)',
          values: points.map((p) => ({ ts: p.ts, v: p.net_tx_bps })),
        },
      ],
      diskIO: [
        {
          key: 'read',
          label: t('hostDetail.series.read'),
          color: 'var(--pg-chart-4)',
          fill: true,
          values: points.map((p) => ({ ts: p.ts, v: p.disk_read_bps })),
        },
        {
          key: 'write',
          label: t('hostDetail.series.write'),
          color: 'var(--pg-chart-3)',
          values: points.map((p) => ({ ts: p.ts, v: p.disk_write_bps })),
        },
      ],
      load: [
        {
          key: 'l1',
          label: '1m',
          color: 'var(--pg-chart-2)',
          fill: true,
          values: points.map((p) => ({ ts: p.ts, v: p.load1 })),
        },
        {
          key: 'l5',
          label: '5m',
          color: 'var(--pg-chart-4)',
          values: points.map((p) => ({ ts: p.ts, v: p.load5 })),
        },
        {
          key: 'l15',
          label: '15m',
          color: 'var(--pg-chart-5)',
          dashed: true,
          values: points.map((p) => ({ ts: p.ts, v: p.load15 })),
        },
      ],
      diskCap: [
        {
          key: 'disk',
          label: t('hostDetail.series.diskUsed'),
          color: 'var(--pg-chart-3)',
          fill: true,
          values: points.map((p) => ({ ts: p.ts, v: p.disk_pct })),
        },
      ],
      softirq: [
        {
          key: 'cpu0_si',
          label: t('router.series.cpu0Softirq'),
          color: 'var(--pg-chart-2)',
          fill: true,
          values: routerPoints.map((p) => ({ ts: p.ts, v: p.cpu0_softirq_pct })),
        },
        {
          key: 'cpu1_si',
          label: t('router.series.cpu1Softirq'),
          color: 'var(--pg-chart-3)',
          values: routerPoints.map((p) => ({ ts: p.ts, v: p.cpu1_softirq_pct })),
        },
      ],
      conntrack: [
        {
          key: 'ct',
          label: t('router.series.conntrack'),
          color: 'var(--pg-chart-2)',
          fill: true,
          values: routerPoints.map((p) => ({ ts: p.ts, v: p.conntrack_entries })),
        },
      ],
      wifiClients: [
        {
          key: 'sta',
          label: t('router.series.clients'),
          color: 'var(--pg-chart-1)',
          fill: true,
          values: routerPoints.map((p) => ({ ts: p.ts, v: p.wifi_clients_count })),
        },
      ],
    };
  }, [points, routerPoints, metrics?.resolution, isRouterHost, t]);

  if (loading && !host) {
    return (
      <div className="py-20 text-center text-xs text-[var(--pg-text-secondary)]">
        {t('hostDetail.loading')}
      </div>
    );
  }

  const backLabel = isRouterHost ? t('hostDetail.backNetwork') : t('hostDetail.back');

  if (error && !host) {
    return (
      <div className="max-w-[1360px] mx-auto pg-card rounded-2xl p-6 text-center space-y-3">
        <div className="text-sm text-[var(--pg-danger)]">{error}</div>
        <button
          onClick={onBack}
          className="px-3 py-1.5 rounded-lg bg-[var(--pg-surface-elevated)] text-xs text-[var(--pg-text)]"
        >
          {backLabel}
        </button>
      </div>
    );
  }

  if (!host) return null;

  const routerRole = (routerSnap?.role || host.config.router_role || '').toLowerCase();
  const handleUnifiedRefresh = async () => {
    setRefreshing(true);
    setScrapeErr('');
    try {
      if (isPromHost || isPullAgent) {
        setScraping(true);
        await api.scrapeHostNow(hostId);
      }
      await fetchAll();
      onHostChanged();
    } catch (err) {
      setScrapeErr(err instanceof Error ? err.message : 'Scrape failed');
    } finally {
      setScraping(false);
      setRefreshing(false);
    }
  };

  const handleDeleteHost = async () => {
    setDeleting(true);
    try {
      await api.deleteHost(hostId);
      onHostChanged();
      onBack();
    } finally {
      setDeleting(false);
    }
  };

  const roleLabel =
    routerRole === 'gateway'
      ? t('router.role.gateway')
      : routerRole === 'ap'
        ? t('router.role.ap')
        : t('router.role.generic');
  const displayTags = isRouterHost
    ? host.tags.filter((tag) => !HIDDEN_ROUTER_TAGS.has(tag.toLowerCase()))
    : host.tags;

  return (
    <div className="max-w-[1360px] mx-auto space-y-5">
      {/* Unified Detail PageHeader (32px back + uniform 32px actions + More menu) */}
      <PageHeader
        compact
        onBack={onBack}
        backLabel={backLabel}
        title={host.name}
        badges={
          <>
            {isRouterHost && (
              <span className="text-[11px] font-medium px-2 py-0.5 rounded-full bg-[var(--pg-surface-elevated)] border border-[var(--pg-border-subtle)] text-[var(--pg-text-secondary)] whitespace-nowrap">
                {roleLabel}
              </span>
            )}
            {isPromApp && (
              <span className="text-[11px] font-medium px-2 py-0.5 rounded-full bg-[var(--pg-accent-soft)] border border-[var(--pg-accent-border)] text-[var(--pg-accent)] whitespace-nowrap">
                {t('hosts.sourceApp')}
              </span>
            )}
            {isPromNode && (
              <span className="text-[11px] font-medium px-2 py-0.5 rounded-full bg-[var(--pg-surface-elevated)] border border-[var(--pg-border-subtle)] text-[var(--pg-text-secondary)] whitespace-nowrap">
                {t('hosts.sourceNode')}
              </span>
            )}
            {isPullAgent && (
              <span className="text-[11px] font-medium px-2 py-0.5 rounded-full bg-[var(--pg-info-soft)] border border-[var(--pg-info-border)] text-[var(--pg-info)] whitespace-nowrap">
                {t('hosts.sourcePull')}
              </span>
            )}
            <span
              className={`inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full text-[11px] font-medium whitespace-nowrap ${
                host.status === 'online'
                  ? 'bg-[var(--pg-ok-soft)] text-[var(--pg-ok)] border border-[var(--pg-ok-border)]'
                  : host.status === 'offline'
                    ? 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)] border border-[var(--pg-danger-border)]'
                    : 'bg-[var(--pg-surface-elevated)] text-[var(--pg-text-secondary)] border border-[var(--pg-border)]'
              }`}
            >
              <span
                className={`w-1.5 h-1.5 rounded-full ${
                  host.status === 'online'
                    ? 'bg-[var(--pg-ok-solid)]'
                    : host.status === 'offline'
                      ? 'bg-[var(--pg-danger-solid)]'
                      : 'bg-[var(--pg-text-muted)]'
                }`}
              />
              {statusLabel(host.status)}
            </span>
            {displayTags.map((tag) => (
              <span
                key={tag}
                className="text-[11px] px-2 py-0.5 rounded-full bg-[var(--pg-surface-elevated)] text-[var(--pg-text-secondary)]"
              >
                {tag}
              </span>
            ))}
          </>
        }
        subtitle={
          <div className="flex flex-wrap items-center gap-x-2.5 gap-y-0.5 text-xs text-[var(--pg-text-secondary)]">
            {host.hostname && <span>{host.hostname}</span>}
            {host.platform && <span>· {host.platform}</span>}
            {host.arch && <span>· {host.arch}</span>}
            {host.kernel && <span>· {t('hostDetail.kernel', { k: host.kernel })}</span>}
            {host.ip_addrs.length > 0 && <span className="font-mono">· {host.ip_addrs.join(', ')}</span>}
          </div>
        }
        actions={
          <>
            <QuickMuteMenu
              entityType="host"
              entityId={host.id}
              entityName={host.name}
              activeSilence={activeSilences.find(
                (s) =>
                  (s.entity_type === '' && s.entity_id === '') ||
                  (s.entity_type === 'host' && (s.entity_id === '' || s.entity_id === host.id)),
              )}
              onChanged={onAlertsChanged}
            />
            <Button
              variant="secondary"
              size="md"
              loading={refreshing || scraping}
              icon={<RefreshCw className="w-3.5 h-3.5" />}
              onClick={handleUnifiedRefresh}
            >
              {t('hostDetail.refreshAndScrape')}
            </Button>
            <MoreMenu
              size="md"
              items={[
                {
                  id: 'settings',
                  label: isPromHost ? t('hostDetail.deviceSettings') : t('hostDetail.settings'),
                  icon: <Settings className="w-3.5 h-3.5" />,
                  onClick: () => setShowSettings(true),
                },
                {
                  id: 'delete',
                  label: t('common.delete'),
                  icon: <Trash2 className="w-3.5 h-3.5" />,
                  danger: true,
                  dividerBefore: true,
                  onClick: () => setConfirmDelete(true),
                },
              ]}
            />
          </>
        }
      />

      {/* Active Incidents Strip */}
      {(() => {
        const hostIncs = activeIncidents.filter(
          (i) =>
            (i.entity_type === 'host' && i.entity_id === host.id) ||
            (i.entity_type === 'container' && i.entity_id.startsWith(`${host.id}:`)),
        );
        if (hostIncs.length === 0) return null;
        return (
          <div className="space-y-1.5">
            {hostIncs.map((inc) => {
              const loc = localizeIncidentText(inc, locale, isRouterHost);
              return (
                <button
                  key={inc.id}
                  type="button"
                  onClick={() => onSelectIncident(inc.id)}
                  className={`w-full text-left rounded-xl border px-3.5 py-2.5 flex items-center justify-between gap-3 text-xs transition-colors duration-150 ${
                    inc.severity === 'critical'
                      ? 'border-[var(--pg-danger-border)] bg-[var(--pg-danger-soft)] text-[var(--pg-danger)]'
                      : 'border-[var(--pg-warn-border)] bg-[var(--pg-warn-soft)] text-[var(--pg-warn)]'
                  }`}
                >
                  <span className="flex items-center gap-2 min-w-0">
                    <AlertTriangle className="w-4 h-4 shrink-0" />
                    <span className="font-semibold truncate">{loc.title}</span>
                    <span className="text-[11px] truncate hidden sm:inline">· {loc.summary}</span>
                  </span>
                  <span className="text-[11px] font-mono shrink-0 whitespace-nowrap">
                    {t('common.inspectIncident')}
                  </span>
                </button>
              );
            })}
          </div>
        );
      })()}

      {/* Unified Hardware & Live Summary Ribbon */}
      <section className="pg-card rounded-2xl overflow-hidden">
        {isPromApp ? (
          <div className="grid grid-cols-2 md:grid-cols-4 divide-y md:divide-y-0 md:divide-x divide-[var(--pg-border-subtle)]">
            <div className="px-5 py-4">
              <div className="flex items-center justify-between text-[11px] font-medium text-[var(--pg-text-muted)] mb-1">
                <span>{t('promApp.procCpu')}</span>
                <Cpu className="w-3.5 h-3.5" />
              </div>
              <div className="text-base font-semibold tabular-nums text-[var(--pg-text)]">
                {host.latest ? `${host.latest.cpu_pct.toFixed(1)}%` : '—'}
              </div>
              <div className="text-[11px] text-[var(--pg-text-secondary)] truncate mt-1 font-mono">
                {host.config.scrape_url}
              </div>
            </div>

            <div className="px-5 py-4">
              <div className="flex items-center justify-between text-[11px] font-medium text-[var(--pg-text-muted)] mb-1">
                <span>{t('promApp.procMem')}</span>
                <HardDrive className="w-3.5 h-3.5" />
              </div>
              <div className="text-base font-semibold tabular-nums text-[var(--pg-text)]">
                {host.latest && host.latest.mem_used_bytes > 0
                  ? formatBytes(host.latest.mem_used_bytes, 1)
                  : '—'}
              </div>
              <div className="text-[11px] text-[var(--pg-text-secondary)] tabular-nums mt-1">
                {host.latest && host.latest.mem_total_bytes > 0
                  ? `${host.latest.mem_pct.toFixed(1)}% / ${formatBytes(host.latest.mem_total_bytes, 0)}`
                  : t('hosts.appRssLabel')}
              </div>
            </div>

            <div className="px-5 py-4">
              <div className="flex items-center justify-between text-[11px] font-medium text-[var(--pg-text-muted)] mb-1">
                <span>{t('promApp.fdsGoroutines')}</span>
                <Activity className="w-3.5 h-3.5" />
              </div>
              <div className="text-base font-semibold tabular-nums text-[var(--pg-text)]">
                {host.latest && (host.latest.procs_total > 0 || host.latest.procs_running > 0)
                  ? t('promApp.fdsLabel', {
                      fds: host.latest.procs_total,
                      go: host.latest.procs_running,
                    })
                  : '—'}
              </div>
              <div className="text-[11px] text-[var(--pg-text-secondary)] tabular-nums mt-1">
                {t('hosts.appMetricsCount', { n: host.config.custom_metrics?.length ?? 0 })}
              </div>
            </div>

            <div className="px-5 py-4">
              <div className="flex items-center justify-between text-[11px] font-medium text-[var(--pg-text-muted)] mb-1">
                <span>{t('hostDetail.uptimeAgent')}</span>
                <Clock className="w-3.5 h-3.5" />
              </div>
              <div className="text-base font-semibold tabular-nums text-[var(--pg-text)]">
                {host.latest && host.latest.uptime_sec > 0 ? formatUptime(host.latest.uptime_sec) : '—'}
              </div>
              <div className="text-[11px] text-[var(--pg-text-secondary)] tabular-nums mt-1 truncate">
                {routerSnap
                  ? t('router.scrapeMeta', {
                      ms: routerSnap.scrape_ms,
                      time: formatRelativeTime(host.last_seen_at),
                    })
                  : t('hostDetail.seenAgo', { time: formatRelativeTime(host.last_seen_at) })}
              </div>
            </div>
          </div>
        ) : (
        <div className="grid grid-cols-2 md:grid-cols-4 divide-y md:divide-y-0 md:divide-x divide-[var(--pg-border-subtle)]">
          <div className="px-5 py-4">
            <div className="flex items-center justify-between text-[11px] font-medium text-[var(--pg-text-muted)] mb-1">
              <span>{t('hostDetail.processor')}</span>
              <Cpu className="w-3.5 h-3.5" />
            </div>
            <div className="text-base font-semibold tabular-nums text-[var(--pg-text)]">
              {host.latest ? `${host.latest.cpu_pct.toFixed(1)}%` : '—'}{' '}
              <span className="text-xs font-normal text-[var(--pg-text-secondary)]">
                ({t('hostDetail.cores', { n: host.cpu_cores || '—' })})
              </span>
            </div>
            <div className="text-[11px] text-[var(--pg-text-secondary)] truncate mt-1 tabular-nums">
              {isRouterHost && routerSnap
                ? t('router.softirqSummary', {
                    c0: routerSnap.cpu0_softirq_pct.toFixed(1),
                    c1: routerSnap.cpu1_softirq_pct.toFixed(1),
                  })
                : host.cpu_model || host.platform || t('hostDetail.awaitingHw')}
            </div>
          </div>

          <div className="px-5 py-4">
            <div className="flex items-center justify-between text-[11px] font-medium text-[var(--pg-text-muted)] mb-1">
              <span>{isRouterHost && routerSnap && routerSnap.mem_avail_bytes > 0 ? t('network.col.memory') : t('hostDetail.memory')}</span>
              <HardDrive className="w-3.5 h-3.5" />
            </div>
            {isRouterHost && routerSnap && routerSnap.mem_avail_bytes > 0 ? (
              <>
                <div className="text-base font-semibold tabular-nums text-[var(--pg-text)]">
                  {t('router.memAvailShort', { avail: formatBytes(routerSnap.mem_avail_bytes, 1) })}{' '}
                  {host.latest && (
                    <span className="text-xs font-normal text-[var(--pg-text-secondary)]">
                      ({host.latest.mem_pct.toFixed(1)}%)
                    </span>
                  )}
                </div>
                <div className="text-[11px] text-[var(--pg-text-secondary)] tabular-nums mt-1">
                  {formatBytes(host.latest?.mem_used_bytes ?? 0, 0)} / {formatBytes(host.mem_total_bytes, 0)}
                </div>
              </>
            ) : (
              <>
                <div className="text-base font-semibold tabular-nums text-[var(--pg-text)]">
                  {host.latest ? `${host.latest.mem_pct.toFixed(1)}%` : '—'}
                </div>
                <div className="text-[11px] text-[var(--pg-text-secondary)] tabular-nums mt-1">
                  {host.latest
                    ? `${formatBytes(host.latest.mem_used_bytes)} / ${formatBytes(host.latest.mem_total_bytes)}`
                    : formatBytes(host.mem_total_bytes)}
                </div>
              </>
            )}
          </div>

          {isRouterHost && routerSnap && routerSnap.role === 'ap' ? (
            <div className="px-5 py-4">
              <div className="flex items-center justify-between text-[11px] font-medium text-[var(--pg-text-muted)] mb-1">
                <span>{t('router.wifiRadio')}</span>
                <span
                  className={`w-2 h-2 rounded-full ${
                    routerSnap.wifi_radio_up === 1 ? 'bg-[var(--pg-ok-solid)]' : 'bg-[var(--pg-danger-solid)]'
                  }`}
                />
              </div>
              <div className="text-base font-semibold tabular-nums text-[var(--pg-text)]">
                {t('router.wifiClients', { n: routerSnap.wifi_clients_count })}
              </div>
              <div className="text-[11px] text-[var(--pg-text-secondary)] truncate tabular-nums mt-1">
                {routerSnap.payload.wifi_radios?.[0]
                  ? `${routerSnap.payload.wifi_radios[0].ssid} · Ch ${routerSnap.payload.wifi_radios[0].channel}`
                  : '5G'}
                {routerSnap.payload.temp_c ? ` · ${t('router.temp', { t: routerSnap.payload.temp_c.toFixed(1) })}` : ''}
              </div>
            </div>
          ) : isRouterHost && routerSnap && routerSnap.conntrack_limit > 0 ? (
            <div className="px-5 py-4">
              <div className="flex items-center justify-between text-[11px] font-medium text-[var(--pg-text-muted)] mb-1">
                <span>{t('router.conntrack')}</span>
                <span
                  className={`w-2 h-2 rounded-full ${
                    routerSnap.conntrack_entries >= 4000 ? 'bg-[var(--pg-warn-solid)]' : 'bg-[var(--pg-ok-solid)]'
                  }`}
                />
              </div>
              <div className="text-base font-semibold tabular-nums text-[var(--pg-text)]">
                {t('router.conntrackEntries', {
                  used: routerSnap.conntrack_entries.toLocaleString(),
                  limit: routerSnap.conntrack_limit.toLocaleString(),
                })}
              </div>
              <div className="text-[11px] text-[var(--pg-text-secondary)] tabular-nums mt-1">
                {routerSnap.payload.temp_c
                  ? t('router.temp', { t: routerSnap.payload.temp_c.toFixed(1) })
                  : routerSnap.payload.wan_interface || '—'}
              </div>
            </div>
          ) : (
            <div className="px-5 py-4">
              <div className="flex items-center justify-between text-[11px] font-medium text-[var(--pg-text-muted)] mb-1">
                <span>{t('hostDetail.storage')}</span>
                <HardDrive className="w-3.5 h-3.5" />
              </div>
              <div className="text-base font-semibold tabular-nums text-[var(--pg-text)]">
                {host.latest && host.latest.disk_total_bytes > 0 ? `${host.latest.disk_pct.toFixed(1)}%` : '—'}
              </div>
              <div className="text-[11px] text-[var(--pg-text-secondary)] tabular-nums mt-1">
                {host.latest && host.latest.disk_total_bytes > 0
                  ? `${formatBytes(host.latest.disk_used_bytes)} / ${formatBytes(host.latest.disk_total_bytes)}`
                  : host.disk_total_bytes > 0
                    ? formatBytes(host.disk_total_bytes)
                    : '—'}
              </div>
            </div>
          )}

          <div className="px-5 py-4">
            <div className="flex items-center justify-between text-[11px] font-medium text-[var(--pg-text-muted)] mb-1">
              <span>{t('hostDetail.uptimeAgent')}</span>
              <Clock className="w-3.5 h-3.5" />
            </div>
            <div className="text-base font-semibold tabular-nums text-[var(--pg-text)]">
              {host.latest ? formatUptime(host.latest.uptime_sec) : '—'}
            </div>
            <div className="text-[11px] text-[var(--pg-text-secondary)] tabular-nums mt-1 truncate">
              {routerSnap
                ? t('router.scrapeMeta', {
                    ms: routerSnap.scrape_ms,
                    time: formatRelativeTime(host.last_seen_at),
                  })
                : `${host.agent_version || t('status.pending')} · ${t('hostDetail.seenAgo', { time: formatRelativeTime(host.last_seen_at) })}`}
            </div>
          </div>
        </div>
        )}
      </section>

      {/* Prometheus Scrape Error Banner */}
      {isPromHost && effectiveScrapeError && (
        <div className="rounded-xl border border-[var(--pg-danger-border)] bg-[var(--pg-danger-soft)] px-3.5 py-2.5 flex items-center gap-2 text-xs text-[var(--pg-danger)]">
          <AlertTriangle className="w-4 h-4 shrink-0" />
          <span className="font-mono break-all">{effectiveScrapeError}</span>
        </div>
      )}

      {/* Gateway Campus Anti-Detection Guards */}
      {isRouterHost && routerSnap && routerSnap.has_campus_guards && <RouterGuardStrip snapshot={routerSnap} />}

      {/* Sticky Time Range Bar (32px Segmented) */}
      <div className="sticky top-[52px] md:top-12 z-10 -mx-1 px-1 py-2 bg-[var(--pg-canvas)]/90 backdrop-blur-xs flex flex-wrap items-center justify-between gap-3">
        <Segmented
          size="md"
          value={customWindow ? ('' as TimeRangePreset) : range}
          onChange={(p) => {
            setCustomWindow(null);
            setRange(p);
          }}
          options={PRESETS.map((p) => ({ value: p, label: <span className="font-mono">{p}</span> }))}
        />

        <div className="flex flex-wrap items-center gap-2 text-xs">
          {customWindow && (
            <div className="flex items-center gap-2 h-8 px-2.5 rounded-[6px] bg-[var(--pg-accent-soft)] text-[var(--pg-accent)] tabular-nums">
              <span>
                {t('hostDetail.zoom', {
                  from: formatClock(customWindow.from, true),
                  to: formatClock(customWindow.to, true),
                })}
              </span>
              <button
                type="button"
                onClick={() => setCustomWindow(null)}
                className="inline-flex items-center gap-1 font-semibold hover:underline whitespace-nowrap"
              >
                <RotateCcw className="w-3 h-3" /> {t('hostDetail.reset')}
              </button>
            </div>
          )}
          <span className="text-[11px] text-[var(--pg-text-muted)]">
            {t('hostDetail.dragHint')}{' '}
            <strong className="font-mono text-[var(--pg-text-secondary)]">
              {metrics?.resolution ?? 'raw'}
            </strong>
          </span>
        </div>
      </div>

      {/* Synchronized Crosshair Charts */}
      <ChartSyncProvider>
        {isPromApp ? (
          <div className="space-y-4">
            {customSeries.length > 0 ? (
              <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
                {customSeries.map((cs, idx) => {
                  const colorVar = `var(--pg-chart-${(idx % 5) + 1})`;
                  const unitLower = (cs.unit || '').toLowerCase();
                  const fmtVal = (v: number) => {
                    if (unitLower === 'b' || unitLower === 'bytes') return formatBytes(v, 1);
                    if (unitLower === 'b/s' || unitLower === 'bytes/s') return formatBytesRate(v);
                    if (unitLower === '%') return `${v.toFixed(1)}%`;
                    const num = Math.abs(v) >= 100 ? v.toFixed(0) : Math.abs(v) >= 10 ? v.toFixed(1) : v.toFixed(2);
                    return cs.unit ? `${num} ${cs.unit}` : num;
                  };
                  return (
                    <SyncChart
                      key={cs.key}
                      title={cs.display_name || cs.metric}
                      subtitle={cs.kind === 'counter' ? `${cs.metric} · /s` : cs.metric}
                      series={[
                        {
                          key: cs.key,
                          label: cs.display_name || cs.metric,
                          color: colorVar,
                          fill: true,
                          values: cs.points.map((p) => ({ ts: p.ts, v: p.value })),
                        },
                      ]}
                      minMax={1}
                      formatValue={fmtVal}
                      onBrushRange={handleBrush}
                      includeDate={includeDate}
                    />
                  );
                })}
              </div>
            ) : (
              <div className="pg-card rounded-2xl p-6 flex flex-col sm:flex-row sm:items-center justify-between gap-3">
                <div className="text-xs text-[var(--pg-text-secondary)]">
                  {t('promApp.noCustomMetrics')}
                </div>
                <Button
                  variant="secondary"
                  size="sm"
                  icon={<Settings className="w-3.5 h-3.5" />}
                  onClick={() => setShowSettings(true)}
                  className="shrink-0"
                >
                  {t('promApp.openSettings')}
                </Button>
              </div>
            )}

            {points.length > 0 && (
              <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
                <SyncChart
                  title={t('promApp.procCpu')}
                  series={chartData.cpu}
                  minMax={10}
                  formatValue={(v) => `${v.toFixed(1)}%`}
                  onBrushRange={handleBrush}
                  includeDate={includeDate}
                />
                <SyncChart
                  title={t('promApp.fdsGoroutines')}
                  series={[
                    {
                      key: 'fds',
                      label: 'Open FDs',
                      color: 'var(--pg-chart-2)',
                      fill: true,
                      values: points.map((p) => ({ ts: p.ts, v: p.procs_total })),
                    },
                    {
                      key: 'go',
                      label: 'Goroutines',
                      color: 'var(--pg-chart-4)',
                      values: points.map((p) => ({ ts: p.ts, v: p.procs_running })),
                    },
                  ]}
                  minMax={10}
                  formatValue={(v) => `${Math.round(v)}`}
                  onBrushRange={handleBrush}
                  includeDate={includeDate}
                />
              </div>
            )}
          </div>
        ) : (
        <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
          <SyncChart
            title={t('hostDetail.chart.cpu')}
            subtitle={
              metrics?.stats
                ? t('hostDetail.avgPeak', {
                    avg: metrics.stats.cpu_avg.toFixed(1),
                    peak: metrics.stats.cpu_max.toFixed(1),
                  })
                : undefined
            }
            series={chartData.cpu}
            fixedMax={100}
            formatValue={(v) => `${v.toFixed(1)}%`}
            onBrushRange={handleBrush}
            includeDate={includeDate}
          />

          <SyncChart
            title={t('hostDetail.chart.mem')}
            subtitle={
              metrics?.stats
                ? t('hostDetail.avgPeak', {
                    avg: metrics.stats.mem_avg.toFixed(1),
                    peak: metrics.stats.mem_max.toFixed(1),
                  })
                : undefined
            }
            series={chartData.mem}
            fixedMax={100}
            formatValue={(v) => `${v.toFixed(1)}%`}
            onBrushRange={handleBrush}
            includeDate={includeDate}
          />

          <SyncChart
            title={
              isRouterHost && routerSnap?.payload.wan_interface
                ? `${t('hostDetail.chart.net')} (${routerSnap.payload.wan_interface})`
                : t('hostDetail.chart.net')
            }
            series={chartData.net}
            minMax={1024}
            formatValue={(v) => formatBytesRate(v)}
            onBrushRange={handleBrush}
            includeDate={includeDate}
          />

          {isRouterHost ? (
            <SyncChart
              title={t('router.chart.softirq')}
              series={chartData.softirq}
              minMax={10}
              formatValue={(v) => `${v.toFixed(1)}%`}
              onBrushRange={handleBrush}
              includeDate={includeDate}
            />
          ) : (
            <SyncChart
              title={t('hostDetail.chart.diskIO')}
              series={chartData.diskIO}
              minMax={1024}
              formatValue={(v) => formatBytesRate(v)}
              onBrushRange={handleBrush}
              includeDate={includeDate}
            />
          )}

          <SyncChart
            title={t('hostDetail.chart.load')}
            series={chartData.load}
            minMax={1}
            formatValue={(v) => v.toFixed(2)}
            onBrushRange={handleBrush}
            includeDate={includeDate}
          />

          {isRouterHost && routerSnap?.role === 'ap' ? (
            <SyncChart
              title={t('router.chart.wifiClients')}
              series={chartData.wifiClients}
              minMax={10}
              formatValue={(v) => `${Math.round(v)}`}
              onBrushRange={handleBrush}
              includeDate={includeDate}
            />
          ) : isRouterHost ? (
            <SyncChart
              title={t('router.chart.conntrack')}
              subtitle={
                routerSnap?.conntrack_limit
                  ? t('router.conntrackEntries', {
                      used: routerSnap.conntrack_entries.toLocaleString(),
                      limit: routerSnap.conntrack_limit.toLocaleString(),
                    })
                  : undefined
              }
              series={chartData.conntrack}
              minMax={1000}
              formatValue={(v) => `${Math.round(v)}`}
              onBrushRange={handleBrush}
              includeDate={includeDate}
            />
          ) : (
            <SyncChart
              title={t('hostDetail.chart.diskCap')}
              subtitle={
                host.latest
                  ? t('hostDetail.procsSummary', {
                      total: host.latest.procs_total,
                      running: host.latest.procs_running,
                    })
                  : undefined
              }
              series={chartData.diskCap}
              fixedMax={100}
              formatValue={(v) => `${v.toFixed(1)}%`}
              onBrushRange={handleBrush}
              includeDate={includeDate}
            />
          )}
        </div>
        )}
      </ChartSyncProvider>

      {/* Router Telemetry Tables OR Docker Containers Section */}
      {isRouterHost && routerSnap ? (
        <div className="space-y-4">
          {(routerSnap.role === 'ap' || (routerSnap.payload.wifi_stations?.length ?? 0) > 0) && (
            <RouterWifiStationsTable snapshot={routerSnap} />
          )}
          {((routerSnap.payload.conntrack_hosts?.length ?? 0) > 0 ||
            (routerSnap.payload.conntrack_lan_total ?? 0) > 0) && (
            <RouterConntrackHostsCard snapshot={routerSnap} records={conntrackRecords} />
          )}
          {(routerSnap.has_campus_guards || (routerSnap.payload.devices?.length ?? 0) > 0) && (
            <RouterDevicesTable snapshot={routerSnap} />
          )}
        </div>
      ) : isPromHost ? null : (
        <div className="pg-card rounded-2xl overflow-hidden">
          <div className="px-5 py-3 border-b border-[var(--pg-border-subtle)] flex flex-wrap items-center justify-between gap-3">
            <div className="flex items-center gap-2 min-w-0">
              <Box className="w-4 h-4 text-[var(--pg-info)] shrink-0" />
              <h2 className="text-[13px] font-semibold text-[var(--pg-text)] whitespace-nowrap">
                {t('hostDetail.containers')}
              </h2>
              <span className="text-xs text-[var(--pg-text-secondary)] tabular-nums whitespace-nowrap">
                {t('hostDetail.containersCount', {
                  running: host.containers_running,
                  total: host.containers_total,
                })}
              </span>
              <span className="hidden xl:inline text-[11px] text-[var(--pg-text-muted)] ml-1">
                · {t('hostDetail.containersHint')}
              </span>
            </div>

            {containers.length > 0 && (
              <div className="flex flex-wrap items-center gap-2">
                <SearchInput
                  value={containerSearch}
                  onChange={setContainerSearch}
                  placeholder={t('hostDetail.containersSearch')}
                  className="w-48 sm:w-56"
                />
                <Button
                  variant={containersAbnormalOnly ? 'primary' : 'secondary'}
                  size="md"
                  onClick={() => setContainersAbnormalOnly((v) => !v)}
                >
                  {t('hostDetail.containersAbnormalOnly')}
                </Button>
              </div>
            )}
          </div>

          {filteredContainers.length === 0 ? (
            <div className="p-8 text-center text-xs text-[var(--pg-text-secondary)]">
              {t('hostDetail.noContainers')}
            </div>
          ) : (
            <div className="overflow-x-auto">
              <table className="w-full text-left border-collapse text-xs">
                <thead>
                  <tr className="border-b border-[var(--pg-border-subtle)] text-[11px] font-medium text-[var(--pg-text-muted)] bg-[var(--pg-canvas)]/35">
                    <th className="py-2.5 pl-4 pr-2 whitespace-nowrap">{t('hostDetail.col.container')}</th>
                    <th className="py-2.5 px-2 whitespace-nowrap">{t('hostDetail.col.image')}</th>
                    <th className="py-2.5 px-2 whitespace-nowrap">{t('hostDetail.col.state')}</th>
                    <th className="py-2.5 px-2 whitespace-nowrap">{t('hostDetail.col.cpu')}</th>
                    <th className="py-2.5 px-2 whitespace-nowrap">{t('hostDetail.col.memory')}</th>
                    <th className="py-2.5 px-2 whitespace-nowrap">{t('hostDetail.col.net')}</th>
                    <th className="py-2.5 pl-2 pr-4 text-right whitespace-nowrap">{t('hostDetail.col.pids')}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-[var(--pg-border-subtle)]">
                  {filteredContainers.map((c) => {
                    const isOpen = selectedCid === c.container_id;
                    const running = c.state.toLowerCase() === 'running';
                    return (
                      <ContainerRowGroup
                        key={c.container_id}
                        container={c}
                        running={running}
                        isOpen={isOpen}
                        loadingHistory={loadingContainer && isOpen}
                        history={isOpen ? containerSeries : []}
                        includeDate={includeDate}
                        onToggle={() => setSelectedCid(isOpen ? null : c.container_id)}
                      />
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        </div>
      )}

      {showSettings && (
        <HostSettingsModal
          host={host}
          onClose={() => setShowSettings(false)}
          onUpdated={() => {
            fetchAll();
            onHostChanged();
          }}
          onDeleted={() => {
            onHostChanged();
            onBack();
          }}
        />
      )}

      {confirmDelete && (
        <ConfirmDialog
          title={t('common.deleteConfirmTitle', { name: host.name })}
          description={t('common.confirmAction')}
          loading={deleting}
          onConfirm={handleDeleteHost}
          onCancel={() => setConfirmDelete(false)}
        />
      )}
    </div>
  );
}

function formatImageLabel(img: string): string {
  if (img.startsWith('sha256:') && img.length > 20) {
    return `${img.slice(0, 17)}…`;
  }
  return img;
}

function ContainerRowGroup({
  container: c,
  running,
  isOpen,
  loadingHistory,
  history,
  includeDate,
  onToggle,
}: {
  container: ContainerMetric;
  running: boolean;
  isOpen: boolean;
  loadingHistory: boolean;
  history: ContainerMetric[];
  includeDate: boolean;
  onToggle: () => void;
}) {
  const { t } = useI18n();
  return (
    <>
      <tr
        onClick={onToggle}
        className={`cursor-pointer transition-colors duration-150 ${
          isOpen ? 'bg-[var(--pg-surface-elevated)]/70' : 'hover:bg-[var(--pg-surface-hover)]'
        }`}
      >
        <td className="py-2.5 pl-4 pr-2">
          <div className="flex items-center gap-1.5">
            {isOpen ? (
              <ChevronDown className="w-3.5 h-3.5 text-[var(--pg-text-muted)] shrink-0" />
            ) : (
              <ChevronRight className="w-3.5 h-3.5 text-[var(--pg-text-muted)] shrink-0" />
            )}
            <div className="min-w-0">
              <div
                title={c.name}
                className="font-semibold text-[var(--pg-text)] truncate max-w-[155px]"
              >
                {c.name}
              </div>
              <div className="text-[11px] font-mono text-[var(--pg-text-secondary)] truncate">
                {c.container_id}
              </div>
            </div>
          </div>
        </td>
        <td
          title={c.image}
          className="py-2.5 px-2 font-mono text-[11px] text-[var(--pg-text-secondary)] max-w-[140px] truncate"
        >
          {formatImageLabel(c.image)}
        </td>
        <td className="py-2.5 px-2 whitespace-nowrap">
          <span
            className={`inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full text-[11px] font-medium ${
              running
                ? 'bg-[var(--pg-ok-soft)] text-[var(--pg-ok)]'
                : 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)]'
            }`}
          >
            <span
              className={`w-1.5 h-1.5 rounded-full ${
                running ? 'bg-[var(--pg-ok-solid)]' : 'bg-[var(--pg-danger-solid)]'
              }`}
            />
            {c.state}
          </span>
          <div className="text-[11px] text-[var(--pg-text-secondary)] mt-0.5 max-w-[115px] truncate" title={c.status_text}>
            {c.status_text}
          </div>
        </td>
        <td className="py-2.5 px-2 tabular-nums font-medium whitespace-nowrap">
          {running ? `${c.cpu_pct.toFixed(2)}%` : '—'}
        </td>
        <td className="py-2.5 px-2 whitespace-nowrap min-w-[118px]">
          {running ? (
            <MetricBar
              value={c.mem_pct}
              label={formatBytes(c.mem_used_bytes, 1)}
              sublabel={c.mem_limit_bytes ? `/ ${formatBytes(c.mem_limit_bytes, 0)}` : undefined}
              compact
            />
          ) : (
            <span className="text-[var(--pg-text-muted)]">—</span>
          )}
        </td>
        <td className="py-2.5 px-2 tabular-nums text-[11px] font-medium whitespace-nowrap">
          {running ? (
            <div className="leading-tight space-y-0.5">
              <div className="text-[var(--pg-ok)]">↓ {formatBytesRate(c.net_rx_bps)}</div>
              <div className="text-[var(--pg-info)]">↑ {formatBytesRate(c.net_tx_bps)}</div>
            </div>
          ) : (
            <span className="text-[var(--pg-text-muted)]">—</span>
          )}
        </td>
        <td className="py-2.5 pl-2 pr-4 text-right tabular-nums whitespace-nowrap text-[var(--pg-text-secondary)]">
          {running ? c.pids : '—'}
        </td>
      </tr>

      {isOpen && (
        <tr>
          <td colSpan={7} className="p-4 bg-[var(--pg-canvas)]/70">
            {loadingHistory ? (
              <div className="py-6 text-center text-xs text-[var(--pg-text-secondary)]">
                {t('hostDetail.loadingContainer')}
              </div>
            ) : (
              <ChartSyncProvider>
                <div className="grid grid-cols-1 lg:grid-cols-3 gap-3">
                  <SyncChart
                    title={`${c.name} · ${t('hostDetail.series.cpu')}`}
                    height={140}
                    minMax={5}
                    series={[
                      {
                        key: 'c_cpu',
                        label: t('hostDetail.series.cpu'),
                        color: 'var(--pg-chart-1)',
                        fill: true,
                        values: history.map((p) => ({ ts: p.ts, v: p.cpu_pct })),
                      },
                    ]}
                    formatValue={(v) => `${v.toFixed(1)}%`}
                    includeDate={includeDate}
                  />
                  <SyncChart
                    title={`${c.name} · ${t('hostDetail.series.mem')}`}
                    height={140}
                    minMax={16 * 1024 * 1024}
                    series={[
                      {
                        key: 'c_mem',
                        label: t('hostDetail.series.mem'),
                        color: 'var(--pg-chart-2)',
                        fill: true,
                        values: history.map((p) => ({ ts: p.ts, v: p.mem_used_bytes })),
                      },
                    ]}
                    formatValue={(v) => formatBytes(v, 1)}
                    includeDate={includeDate}
                  />
                  <SyncChart
                    title={`${c.name} · ${t('hosts.col.network')}`}
                    height={140}
                    minMax={1024}
                    series={[
                      {
                        key: 'c_rx',
                        label: t('hostDetail.series.rx'),
                        color: 'var(--pg-chart-1)',
                        fill: true,
                        values: history.map((p) => ({ ts: p.ts, v: p.net_rx_bps })),
                      },
                      {
                        key: 'c_tx',
                        label: t('hostDetail.series.tx'),
                        color: 'var(--pg-chart-2)',
                        values: history.map((p) => ({ ts: p.ts, v: p.net_tx_bps })),
                      },
                    ]}
                    formatValue={(v) => formatBytesRate(v)}
                    includeDate={includeDate}
                  />
                </div>
              </ChartSyncProvider>
            )}
          </td>
        </tr>
      )}
    </>
  );
}
