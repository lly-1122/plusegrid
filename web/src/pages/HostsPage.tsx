import { useMemo, useState } from 'react';
import {
  AlertTriangle,
  ArrowDown,
  ArrowUp,
  ArrowUpDown,
  Box,
  CheckCircle2,
  LayoutGrid,
  List,
  Plus,
  Search,
  Server,
  ShieldAlert,
} from 'lucide-react';
import { formatBytes, formatBytesRate } from '../api/client';
import { MetricBar } from '../components/MetricBar';
import { useI18n } from '../i18n';
import { localizeIncidentText } from '../i18n/incidentText';
import type { FleetSummary, HostOverview, Incident } from '../types/monitor';

interface HostsPageProps {
  summary: FleetSummary;
  hosts: HostOverview[];
  activeIncidents: Incident[];
  loading: boolean;
  onSelectHost: (id: string) => void;
  onSelectIncident: (id: string) => void;
  onAddHost: () => void;
}

type SortKey = 'name' | 'status' | 'cpu' | 'mem' | 'disk' | 'net';

export function HostsPage({
  summary,
  hosts,
  activeIncidents,
  loading,
  onSelectHost,
  onSelectIncident,
  onAddHost,
}: HostsPageProps) {
  const { locale, t, formatRelativeTime, formatUptime } = useI18n();
  const [viewMode, setViewMode] = useState<'table' | 'cards'>(() => {
    return (localStorage.getItem('pg_hosts_view') as 'table' | 'cards') || 'table';
  });
  const [search, setSearch] = useState('');
  const [statusFilter, setStatusFilter] = useState<'all' | 'online' | 'warning' | 'offline'>('all');
  const [sortKey, setSortKey] = useState<SortKey>('name');
  const [sortDir, setSortDir] = useState<'asc' | 'desc'>('asc');

  const incidentsByHost = useMemo(() => {
    const map = new Map<string, Incident[]>();
    for (const inc of activeIncidents) {
      let hid = '';
      if (inc.entity_type === 'host') hid = inc.entity_id;
      else if (inc.entity_type === 'container') hid = inc.entity_id.split(':')[0];
      if (!hid) continue;
      const list = map.get(hid) ?? [];
      list.push(inc);
      map.set(hid, list);
    }
    return map;
  }, [activeIncidents]);

  const switchView = (mode: 'table' | 'cards') => {
    setViewMode(mode);
    localStorage.setItem('pg_hosts_view', mode);
  };

  const toggleSort = (key: SortKey) => {
    if (sortKey === key) {
      setSortDir((d) => (d === 'asc' ? 'desc' : 'asc'));
    } else {
      setSortKey(key);
      setSortDir(key === 'name' ? 'asc' : 'desc');
    }
  };

  const filteredHosts = useMemo(() => {
    const q = search.trim().toLowerCase();
    const list = hosts.filter((h) => {
      if (statusFilter === 'online' && h.status !== 'online') return false;
      if (statusFilter === 'offline' && h.status === 'online') return false;
      if (statusFilter === 'warning' && h.health !== 'warning') return false;
      if (!q) return true;
      return (
        h.name.toLowerCase().includes(q) ||
        h.hostname.toLowerCase().includes(q) ||
        h.platform.toLowerCase().includes(q) ||
        h.ip_addrs.some((ip) => ip.includes(q)) ||
        h.tags.some((tag) => tag.toLowerCase().includes(q))
      );
    });

    const mult = sortDir === 'asc' ? 1 : -1;
    return [...list].sort((a, b) => {
      switch (sortKey) {
        case 'name':
          return a.name.localeCompare(b.name) * mult;
        case 'status':
          return a.status.localeCompare(b.status) * mult;
        case 'cpu':
          return ((a.latest?.cpu_pct ?? -1) - (b.latest?.cpu_pct ?? -1)) * mult;
        case 'mem':
          return ((a.latest?.mem_pct ?? -1) - (b.latest?.mem_pct ?? -1)) * mult;
        case 'disk':
          return ((a.latest?.disk_pct ?? -1) - (b.latest?.disk_pct ?? -1)) * mult;
        case 'net': {
          const na = a.status === 'online' ? (a.latest?.net_rx_bps ?? 0) + (a.latest?.net_tx_bps ?? 0) : -1;
          const nb = b.status === 'online' ? (b.latest?.net_rx_bps ?? 0) + (b.latest?.net_tx_bps ?? 0) : -1;
          return (na - nb) * mult;
        }
      }
    });
  }, [hosts, search, statusFilter, sortKey, sortDir]);

  const fleetState =
    summary.total === 0
      ? {
          label: t('hosts.noHostsYet'),
          tone: 'muted' as const,
          iconBg: 'bg-[var(--pg-surface-elevated)] text-[var(--pg-text-muted)]',
          text: 'text-[var(--pg-text-secondary)]',
        }
      : summary.offline > 0
        ? {
            label: t('hosts.hostOffline', { n: summary.offline }),
            tone: 'danger' as const,
            iconBg: 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)]',
            text: 'text-[var(--pg-danger)]',
          }
        : summary.warning > 0
          ? {
              label: t('hosts.resourceWarning', { n: summary.warning }),
              tone: 'warn' as const,
              iconBg: 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)]',
              text: 'text-[var(--pg-warn)]',
            }
          : {
              label: t('hosts.allOperational'),
              tone: 'ok' as const,
              iconBg: 'bg-[var(--pg-ok-soft)] text-[var(--pg-ok)]',
              text: 'text-[var(--pg-text)]',
            };

  const renderHostAlertPill = (hostId: string) => {
    const hostIncs = incidentsByHost.get(hostId);
    if (!hostIncs || hostIncs.length === 0) return null;
    const first = hostIncs[0];
    const hasCrit = hostIncs.some((i) => i.severity === 'critical');
    return (
      <button
        type="button"
        title={localizeIncidentText(first, locale).title}
        onClick={(e) => {
          e.stopPropagation();
          onSelectIncident(first.id);
        }}
        className={`inline-flex items-center gap-1 px-1.5 py-0.5 rounded text-[11px] font-medium shrink-0 whitespace-nowrap transition-colors duration-150 ${
          hasCrit
            ? 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)] border border-[var(--pg-danger-border)]'
            : 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)] border border-[var(--pg-warn-border)]'
        }`}
      >
        <AlertTriangle className="w-2.5 h-2.5" />
        {hostIncs.length > 1 ? t('common.alertsCount', { n: hostIncs.length }) : t('common.alert')}
      </button>
    );
  };

  const toolbar = (
    <div className="px-4 py-2.5 flex flex-wrap items-center justify-between gap-3">
      <div className="flex flex-wrap items-center gap-2.5 flex-1 min-w-[220px]">
        <div className="relative flex-1 max-w-xs">
          <Search className="w-3.5 h-3.5 text-[var(--pg-text-muted)] absolute left-3 top-1/2 -translate-y-1/2" />
          <input
            type="text"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            placeholder={t('hosts.searchPlaceholder')}
            className="pg-input w-full rounded-lg pl-8 pr-3 py-1.5 text-xs"
          />
        </div>

        <div className="inline-flex items-center gap-0.5 rounded-lg bg-[var(--pg-canvas)]/75 p-0.5 text-xs overflow-x-auto">
          {(
            [
              ['all', `${t('hosts.filterAll')} (${summary.total})`],
              ['online', `${t('hosts.filterOnline')} (${summary.online})`],
              ['warning', `${t('hosts.filterWarning')} (${summary.warning})`],
              ['offline', `${t('hosts.filterOffline')} (${summary.offline + summary.pending})`],
            ] as const
          ).map(([k, label]) => (
            <button
              key={k}
              onClick={() => setStatusFilter(k)}
              className={`px-2.5 py-1 rounded-md transition-colors duration-150 tabular-nums whitespace-nowrap ${
                statusFilter === k
                  ? 'bg-[var(--pg-surface)] text-[var(--pg-text)] font-medium shadow-xs'
                  : 'text-[var(--pg-text-muted)] hover:text-[var(--pg-text-secondary)] font-normal'
              }`}
            >
              {label}
            </button>
          ))}
        </div>
      </div>

      <div className="inline-flex items-center gap-0.5 rounded-lg bg-[var(--pg-canvas)]/75 p-0.5">
        <button
          onClick={() => switchView('table')}
          className={`px-2.5 py-1 rounded-md text-xs flex items-center gap-1.5 transition-colors duration-150 whitespace-nowrap ${
            viewMode === 'table'
              ? 'bg-[var(--pg-surface)] text-[var(--pg-text)] font-medium shadow-xs'
              : 'text-[var(--pg-text-muted)] hover:text-[var(--pg-text-secondary)]'
          }`}
        >
          <List className="w-3.5 h-3.5" /> {t('hosts.viewTable')}
        </button>
        <button
          onClick={() => switchView('cards')}
          className={`px-2.5 py-1 rounded-md text-xs flex items-center gap-1.5 transition-colors duration-150 whitespace-nowrap ${
            viewMode === 'cards'
              ? 'bg-[var(--pg-surface)] text-[var(--pg-text)] font-medium shadow-xs'
              : 'text-[var(--pg-text-muted)] hover:text-[var(--pg-text-secondary)]'
          }`}
        >
          <LayoutGrid className="w-3.5 h-3.5" /> {t('hosts.viewCards')}
        </button>
      </div>
    </div>
  );

  return (
    <div className="max-w-[1380px] mx-auto space-y-5">
      {/* Unified Operational Posture Summary Ribbon */}
      <section className="pg-card pg-hero rounded-2xl overflow-hidden">
        <div className="grid grid-cols-1 lg:grid-cols-12 divide-y lg:divide-y-0 lg:divide-x divide-[var(--pg-border-subtle)]">
          <div className="lg:col-span-5 px-5 py-4 flex items-center gap-3.5">
            <div className={`w-9 h-9 rounded-xl shrink-0 flex items-center justify-center ${fleetState.iconBg}`}>
              {fleetState.tone === 'danger' ? (
                <ShieldAlert className="w-4 h-4" />
              ) : fleetState.tone === 'warn' ? (
                <AlertTriangle className="w-4 h-4" />
              ) : fleetState.tone === 'ok' ? (
                <CheckCircle2 className="w-4 h-4" />
              ) : (
                <Server className="w-4 h-4" />
              )}
            </div>
            <div className="min-w-0">
              <div className={`text-[15px] font-semibold tracking-tight leading-snug ${fleetState.text}`}>
                {fleetState.label}
              </div>
              <div className="text-xs text-[var(--pg-text-secondary)] mt-0.5 tabular-nums">
                {t('hosts.onlineRatio', { online: summary.online, total: summary.total })}
                {summary.pending > 0 ? t('hosts.pendingCount', { n: summary.pending }) : ''}
              </div>
            </div>
          </div>

          <div className="lg:col-span-7 grid grid-cols-3 divide-x divide-[var(--pg-border-subtle)]">
            <div className="px-5 py-4">
              <div className="text-[11px] font-medium text-[var(--pg-text-muted)]">{t('hosts.avgCpu')}</div>
              <div className="text-[30px] font-semibold tracking-tight tabular-nums text-[var(--pg-text)] mt-1 leading-tight">
                {summary.avg_cpu.toFixed(1)}%
              </div>
              <div className="mt-2 h-1 rounded-full bg-[var(--pg-surface-elevated)] overflow-hidden">
                <div
                  className={`h-full rounded-full ${
                    summary.avg_cpu >= 85
                      ? 'bg-[var(--pg-danger-solid)]'
                      : summary.avg_cpu >= 70
                        ? 'bg-[var(--pg-warn-solid)]'
                        : 'bg-[var(--pg-ok-solid)]'
                  }`}
                  style={{ width: `${Math.min(100, Math.max(summary.avg_cpu > 0 ? 2 : 0, summary.avg_cpu))}%` }}
                />
              </div>
            </div>

            <div className="px-5 py-4">
              <div className="text-[11px] font-medium text-[var(--pg-text-muted)]">{t('hosts.avgMem')}</div>
              <div className="text-[30px] font-semibold tracking-tight tabular-nums text-[var(--pg-text)] mt-1 leading-tight">
                {summary.avg_mem.toFixed(1)}%
              </div>
              <div className="mt-2 h-1 rounded-full bg-[var(--pg-surface-elevated)] overflow-hidden">
                <div
                  className={`h-full rounded-full ${
                    summary.avg_mem >= 90
                      ? 'bg-[var(--pg-danger-solid)]'
                      : summary.avg_mem >= 75
                        ? 'bg-[var(--pg-warn-solid)]'
                        : 'bg-[var(--pg-info-solid)]'
                  }`}
                  style={{ width: `${Math.min(100, Math.max(summary.avg_mem > 0 ? 2 : 0, summary.avg_mem))}%` }}
                />
              </div>
            </div>

            <div className="px-5 py-4">
              <div className="text-[11px] font-medium text-[var(--pg-text-muted)]">
                {t('hosts.dockerContainers')}
              </div>
              <div className="text-[30px] font-semibold tracking-tight tabular-nums text-[var(--pg-text)] mt-1 leading-tight">
                {summary.containers_running}
                <span className="text-sm font-normal text-[var(--pg-text-secondary)]">
                  {' '}
                  / {summary.containers_total}
                </span>
              </div>
              <div className="text-[11px] text-[var(--pg-text-muted)] mt-1 truncate">
                {t('hosts.runningAcrossHosts')}
              </div>
            </div>
          </div>
        </div>
      </section>

      {/* Empty State */}
      {!loading && hosts.length === 0 ? (
        <div className="pg-card rounded-2xl p-12 text-center">
          <div className="w-12 h-12 rounded-2xl bg-[var(--pg-accent-soft)] border border-[var(--pg-accent-border)] text-[var(--pg-accent)] flex items-center justify-center mx-auto mb-3.5">
            <Server className="w-6 h-6" />
          </div>
          <h3 className="text-base font-semibold text-[var(--pg-text)]">{t('hosts.emptyTitle')}</h3>
          <p className="text-xs text-[var(--pg-text-secondary)] max-w-md mx-auto mt-1.5">
            {t('hosts.emptyDesc')}
          </p>
          <button
            onClick={onAddHost}
            className="pg-btn-primary mt-5 inline-flex items-center gap-1.5 px-4 py-2 rounded-lg text-xs font-semibold whitespace-nowrap"
          >
            <Plus className="w-4 h-4" /> {t('hosts.addFirst')}
          </button>
        </div>
      ) : viewMode === 'table' ? (
        <section className="pg-card rounded-2xl overflow-hidden">
          <div className="border-b border-[var(--pg-border-subtle)]">{toolbar}</div>
          <div className="overflow-x-auto">
            <table className="w-full text-left border-collapse">
              <thead>
                <tr className="border-b border-[var(--pg-border-subtle)] text-[11px] font-medium text-[var(--pg-text-muted)] bg-[var(--pg-canvas)]/35">
                  <th className="py-2.5 pl-4 pr-2 whitespace-nowrap">
                    <SortBtn label={t('hosts.col.host')} active={sortKey === 'name'} onClick={() => toggleSort('name')} />
                  </th>
                  <th className="py-2.5 px-2 whitespace-nowrap">
                    <SortBtn label={t('hosts.col.cpu')} active={sortKey === 'cpu'} onClick={() => toggleSort('cpu')} />
                  </th>
                  <th className="py-2.5 px-2 whitespace-nowrap">
                    <SortBtn label={t('hosts.col.memory')} active={sortKey === 'mem'} onClick={() => toggleSort('mem')} />
                  </th>
                  <th className="py-2.5 px-2 whitespace-nowrap">
                    <SortBtn label={t('hosts.col.disk')} active={sortKey === 'disk'} onClick={() => toggleSort('disk')} />
                  </th>
                  <th className="py-2.5 px-2 whitespace-nowrap">
                    <SortBtn label={t('hosts.col.network')} active={sortKey === 'net'} onClick={() => toggleSort('net')} />
                  </th>
                  <th className="py-2.5 px-2 whitespace-nowrap">{t('hosts.col.load')}</th>
                  <th className="py-2.5 px-2 whitespace-nowrap">{t('hosts.col.docker')}</th>
                  <th className="py-2.5 pl-2 pr-4 text-right whitespace-nowrap">{t('hosts.col.agent')}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--pg-border-subtle)] text-xs">
                {filteredHosts.map((h) => {
                  const isOffline = h.status !== 'online';
                  return (
                    <tr
                      key={h.id}
                      onClick={() => onSelectHost(h.id)}
                      className="cursor-pointer hover:bg-[var(--pg-surface-hover)] transition-colors duration-150"
                    >
                      <td className="py-3.5 pl-4 pr-2">
                        <div className="flex items-center gap-2 min-w-[148px] max-w-[215px]">
                          <StatusDot status={h.status} health={h.health} />
                          <div className="min-w-0">
                            <div className="font-semibold text-[13px] text-[var(--pg-text)] truncate flex items-center gap-1.5">
                              <span className={`truncate ${isOffline ? 'text-[var(--pg-text-secondary)]' : ''}`}>{h.name}</span>
                              {renderHostAlertPill(h.id)}
                              {h.tags.slice(0, 1).map((tag) => (
                                <span
                                  key={tag}
                                  className="text-[11px] font-normal px-1.5 py-0.5 rounded bg-[var(--pg-surface-elevated)] text-[var(--pg-text-secondary)] shrink-0"
                                >
                                  {tag}
                                </span>
                              ))}
                            </div>
                            <div
                              className="text-[11px] text-[var(--pg-text-secondary)] truncate mt-0.5"
                              title={[h.platform || h.os, h.arch, h.ip_addrs[0]].filter(Boolean).join(' · ')}
                            >
                              {h.platform || h.os || t('hosts.awaitingAgent')}
                              {h.ip_addrs[0] ? ` · ${h.ip_addrs[0]}` : ''}
                            </div>
                          </div>
                        </div>
                      </td>

                      <td className="py-3.5 px-2">
                        {h.latest ? (
                          <MetricBar
                            value={h.latest.cpu_pct}
                            sublabel={h.cpu_cores ? `${h.cpu_cores}c` : undefined}
                            compact
                            muted={isOffline}
                          />
                        ) : (
                          <span className="text-[var(--pg-text-muted)]">—</span>
                        )}
                      </td>

                      <td className="py-3.5 px-2">
                        {h.latest ? (
                          <MetricBar
                            value={h.latest.mem_pct}
                            sublabel={
                              h.latest.mem_total_bytes
                                ? formatBytes(h.latest.mem_used_bytes, 1)
                                : undefined
                            }
                            compact
                            muted={isOffline}
                          />
                        ) : (
                          <span className="text-[var(--pg-text-muted)]">—</span>
                        )}
                      </td>

                      <td className="py-3.5 px-2">
                        {h.latest && h.latest.disk_total_bytes > 0 ? (
                          <MetricBar
                            value={h.latest.disk_pct}
                            warnAt={80}
                            critAt={90}
                            sublabel={formatBytes(h.latest.disk_total_bytes, 0)}
                            compact
                            muted={isOffline}
                          />
                        ) : (
                          <span className="text-[var(--pg-text-muted)]">—</span>
                        )}
                      </td>

                      <td className="py-3.5 px-2 tabular-nums whitespace-nowrap">
                        {h.latest && !isOffline ? (
                          <div className="space-y-0.5 text-[11px] font-medium">
                            <div className="flex items-center gap-0.5 text-[var(--pg-ok)]">
                              <ArrowDown className="w-3 h-3 shrink-0" />
                              {formatBytesRate(h.latest.net_rx_bps)}
                            </div>
                            <div className="flex items-center gap-0.5 text-[var(--pg-info)]">
                              <ArrowUp className="w-3 h-3 shrink-0" />
                              {formatBytesRate(h.latest.net_tx_bps)}
                            </div>
                          </div>
                        ) : (
                          <span className="text-[var(--pg-text-muted)]">—</span>
                        )}
                      </td>

                      <td className="py-3.5 px-2 tabular-nums whitespace-nowrap">
                        {h.latest ? (
                          <div>
                            <div className={`font-medium ${isOffline ? 'text-[var(--pg-text-secondary)]' : 'text-[var(--pg-text)]'}`}>
                              {h.latest.load1.toFixed(2)}{' '}
                              <span className="text-[var(--pg-text-secondary)] font-normal">
                                / {h.latest.load5.toFixed(2)}
                              </span>
                            </div>
                            <div className="text-[11px] text-[var(--pg-text-secondary)]">
                              {formatUptime(h.latest.uptime_sec)}
                            </div>
                          </div>
                        ) : (
                          <span className="text-[var(--pg-text-muted)]">—</span>
                        )}
                      </td>

                      <td className="py-3.5 px-2 tabular-nums whitespace-nowrap">
                        {h.containers_total > 0 ? (
                          <span
                            className={`inline-flex items-center gap-1 px-1.5 py-0.5 rounded-full text-[11px] font-medium border ${
                              isOffline
                                ? 'bg-[var(--pg-surface-elevated)] text-[var(--pg-text-secondary)] border-[var(--pg-border)]'
                                : 'bg-[var(--pg-info-soft)] text-[var(--pg-info)] border-[var(--pg-info-border)]'
                            }`}
                          >
                            <Box className="w-3 h-3 shrink-0" />
                            {h.containers_running}/{h.containers_total}
                          </span>
                        ) : (
                          <span className="text-[var(--pg-text-muted)]">—</span>
                        )}
                      </td>

                      <td className="py-3.5 pl-2 pr-4 text-right whitespace-nowrap">
                        <div
                          className="font-mono text-[11px] text-[var(--pg-text-secondary)] max-w-[96px] truncate ml-auto"
                          title={h.agent_version || t('status.pending')}
                        >
                          {h.agent_version || t('status.pending')}
                        </div>
                        <div className="text-[11px] text-[var(--pg-text-secondary)] tabular-nums">
                          {formatRelativeTime(h.last_seen_at)}
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </section>
      ) : (
        <div className="space-y-4">
          <div className="pg-card rounded-2xl overflow-hidden">{toolbar}</div>
          <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-4">
            {filteredHosts.map((h) => {
              const isOffline = h.status !== 'online';
              return (
                <div
                  key={h.id}
                  onClick={() => onSelectHost(h.id)}
                  className="pg-card pg-card-hover rounded-2xl p-5 cursor-pointer space-y-4"
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="flex items-center gap-2.5 min-w-0">
                      <StatusDot status={h.status} health={h.health} />
                      <div className="min-w-0">
                        <div className="text-[15px] font-semibold truncate flex items-center gap-1.5">
                          <span className={isOffline ? 'text-[var(--pg-text-secondary)]' : 'text-[var(--pg-text)]'}>
                            {h.name}
                          </span>
                          {renderHostAlertPill(h.id)}
                        </div>
                        <div className="text-[11px] text-[var(--pg-text-secondary)] truncate">
                          {h.platform || h.os || t('status.pending')}{' '}
                          {h.ip_addrs[0] ? `· ${h.ip_addrs[0]}` : ''}
                        </div>
                      </div>
                    </div>
                    <span className="text-[11px] font-mono text-[var(--pg-text-secondary)] shrink-0 tabular-nums">
                      {formatRelativeTime(h.last_seen_at)}
                    </span>
                  </div>

                  {h.latest ? (
                    <>
                      <div className="grid grid-cols-3 gap-3">
                        <MetricBar value={h.latest.cpu_pct} label={`CPU ${h.latest.cpu_pct.toFixed(0)}%`} compact muted={isOffline} />
                        <MetricBar value={h.latest.mem_pct} label={`${t('hosts.col.memory')} ${h.latest.mem_pct.toFixed(0)}%`} compact muted={isOffline} />
                        <MetricBar value={h.latest.disk_pct} label={`${t('hosts.col.disk')} ${h.latest.disk_pct.toFixed(0)}%`} warnAt={80} compact muted={isOffline} />
                      </div>
                      <div className="flex items-center justify-between pt-2.5 border-t border-[var(--pg-border-subtle)] text-[11px] text-[var(--pg-text-secondary)] tabular-nums">
                        {!isOffline ? (
                          <span className="flex items-center gap-2.5 font-medium">
                            <span className="text-[var(--pg-ok)]">↓ {formatBytesRate(h.latest.net_rx_bps)}</span>
                            <span className="text-[var(--pg-info)]">↑ {formatBytesRate(h.latest.net_tx_bps)}</span>
                          </span>
                        ) : (
                          <span className="text-[var(--pg-text-muted)]">—</span>
                        )}
                        <span className="flex items-center gap-2">
                          <span className={isOffline ? 'text-[var(--pg-text-secondary)]' : ''}>
                            {t('hosts.loadLabel', { val: h.latest.load1.toFixed(2) })}
                          </span>
                          {h.containers_total > 0 && (
                            <span className={isOffline ? 'text-[var(--pg-text-secondary)]' : 'text-[var(--pg-info)] font-medium'}>
                              {t('hosts.ctrShort', { run: h.containers_running, total: h.containers_total })}
                            </span>
                          )}
                        </span>
                      </div>
                    </>
                  ) : (
                    <div className="py-3 text-xs text-[var(--pg-text-secondary)] text-center rounded-lg bg-[var(--pg-surface-elevated)]/60">
                      {t('hosts.waitingHeartbeat')}
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        </div>
      )}
    </div>
  );
}

function StatusDot({ status, health }: { status: string; health: string }) {
  if (status === 'online') {
    const color = health === 'warning' ? 'bg-[var(--pg-warn-solid)]' : 'bg-[var(--pg-ok-solid)]';
    return (
      <span className="relative flex h-2.5 w-2.5 shrink-0">
        <span className={`animate-ping absolute inline-flex h-full w-full rounded-full ${color} opacity-35`} />
        <span className={`relative inline-flex rounded-full h-2.5 w-2.5 ${color}`} />
      </span>
    );
  }
  if (status === 'offline') {
    return <span className="inline-flex rounded-full h-2.5 w-2.5 bg-[var(--pg-danger-solid)]/80 shrink-0" />;
  }
  return <span className="inline-flex rounded-full h-2.5 w-2.5 bg-[var(--pg-text-muted)]/50 shrink-0" />;
}

function SortBtn({ label, active, onClick }: { label: string; active: boolean; onClick: () => void }) {
  return (
    <button
      type="button"
      onClick={onClick}
      className={`inline-flex items-center gap-1 hover:text-[var(--pg-text)] transition-colors duration-150 ${
        active ? 'text-[var(--pg-text)]' : ''
      }`}
    >
      {label}
      <ArrowUpDown className="w-3 h-3 opacity-60" />
    </button>
  );
}
