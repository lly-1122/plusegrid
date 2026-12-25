import { useMemo, useState } from 'react';
import {
  AlertTriangle,
  ArrowDown,
  ArrowUp,
  ArrowUpDown,
  BellOff,
  CheckCircle2,
  ExternalLink,
  LayoutGrid,
  List,
  Plus,
  Router,
  Settings,
  ShieldAlert,
} from 'lucide-react';
import { api, formatBytes, formatBytesRate } from '../api/client';
import { HostSettingsModal } from '../components/HostSettingsModal';
import { MetricBar } from '../components/MetricBar';
import {
  Button,
  EmptyState,
  MoreMenu,
  PageHeader,
  SearchInput,
  Segmented,
  Toolbar,
  useViewportTier,
} from '../components/ui';
import { useI18n } from '../i18n';
import { localizeIncidentText } from '../i18n/incidentText';
import type { HostOverview, Incident } from '../types/monitor';

interface NetworkPageProps {
  devices: HostOverview[];
  activeIncidents: Incident[];
  loading: boolean;
  onSelectDevice: (id: string) => void;
  onSelectIncident: (id: string) => void;
  onAddDevice: () => void;
  onChanged: () => void;
  onAlertsChanged: () => void;
}

type SortKey = 'role' | 'name' | 'cpu' | 'mem' | 'net';

function resolveRole(h: HostOverview): 'gateway' | 'ap' | 'generic' {
  const r = (h.router?.role || h.config.router_role || '').toLowerCase();
  if (r === 'gateway') return 'gateway';
  if (r === 'ap') return 'ap';
  return 'generic';
}

function rolePriority(role: 'gateway' | 'ap' | 'generic'): number {
  if (role === 'gateway') return 0;
  if (role === 'ap') return 1;
  return 2;
}

function getAvailMemBytes(h: HostOverview): number {
  if (h.router && h.router.mem_avail_bytes > 0) return h.router.mem_avail_bytes;
  if (h.latest && h.latest.mem_total_bytes > 0) {
    return Math.max(0, h.latest.mem_total_bytes - h.latest.mem_used_bytes);
  }
  return 0;
}

export function NetworkPage({
  devices,
  activeIncidents,
  loading,
  onSelectDevice,
  onSelectIncident,
  onAddDevice,
  onChanged,
  onAlertsChanged,
}: NetworkPageProps) {
  const { locale, t, formatRelativeTime } = useI18n();
  const { isMobile } = useViewportTier();
  const [viewMode, setViewMode] = useState<'table' | 'cards'>(() => {
    return (localStorage.getItem('pg_network_view') as 'table' | 'cards') || 'table';
  });
  const effectiveView = isMobile ? 'cards' : viewMode;
  const [search, setSearch] = useState('');
  const [statusFilter, setStatusFilter] = useState<'all' | 'online' | 'warning' | 'offline'>('all');
  const [sortKey, setSortKey] = useState<SortKey>('role');
  const [sortDir, setSortDir] = useState<'asc' | 'desc'>('asc');
  const [settingsDevice, setSettingsDevice] = useState<HostOverview | null>(null);

  const quickMute = async (h: HostOverview, minutes: number) => {
    await api.createSilence({
      name: t('mute.namePrefix', { name: h.name }),
      entity_type: 'host',
      entity_id: h.id,
      duration_minutes: minutes,
      comment: `${minutes >= 60 ? `${minutes / 60}h` : `${minutes}m`}`,
    });
    onAlertsChanged();
  };

  const renderRowMoreMenu = (h: HostOverview) => (
    <MoreMenu
      size="sm"
      variant="ghost"
      stopPropagation
      items={[
        {
          id: 'open',
          label: t('hosts.openDetail'),
          icon: <ExternalLink className="w-3.5 h-3.5" />,
          onClick: () => onSelectDevice(h.id),
        },
        {
          id: 'mute-1h',
          label: t('hosts.quickMute1h'),
          icon: <BellOff className="w-3.5 h-3.5" />,
          dividerBefore: true,
          onClick: () => quickMute(h, 60),
        },
        {
          id: 'mute-4h',
          label: t('hosts.quickMute4h'),
          icon: <BellOff className="w-3.5 h-3.5" />,
          onClick: () => quickMute(h, 240),
        },
        {
          id: 'mute-24h',
          label: t('hosts.quickMute24h'),
          icon: <BellOff className="w-3.5 h-3.5" />,
          onClick: () => quickMute(h, 1440),
        },
        {
          id: 'settings',
          label: t('hostDetail.deviceSettings'),
          icon: <Settings className="w-3.5 h-3.5" />,
          dividerBefore: true,
          onClick: () => setSettingsDevice(h),
        },
      ]}
    />
  );

  const incidentsByHost = useMemo(() => {
    const map = new Map<string, Incident[]>();
    for (const inc of activeIncidents) {
      if (inc.entity_type !== 'host' || !inc.entity_id) continue;
      const list = map.get(inc.entity_id) ?? [];
      list.push(inc);
      map.set(inc.entity_id, list);
    }
    return map;
  }, [activeIncidents]);

  const stats = useMemo(() => {
    let online = 0;
    let offline = 0;
    let pending = 0;
    let warning = 0;

    let guardTotal = 0;
    let guardOk = 0;
    let guardBad = 0;

    let primaryCTEntries = 0;
    let primaryCTLimit = 0;

    let wifiClientsTotal = 0;
    let apRadiosTotal = 0;
    let apRadiosUp = 0;

    for (const d of devices) {
      if (d.status === 'online') online++;
      else if (d.status === 'pending') pending++;
      else offline++;
      if (d.status === 'online' && d.health === 'warning') warning++;

      const r = d.router;
      if (!r || d.status !== 'online') continue;

      if (r.has_campus_guards) {
        const checks = [r.ua3f_up, r.ttl_hl_128_ok, r.wan6_keepalive_ok, r.campus_auth_ok].filter((v) => v >= 0);
        guardTotal += checks.length;
        for (const v of checks) {
          if (v === 1) guardOk++;
          else guardBad++;
        }
      }
      if (r.conntrack_limit > 0 && r.conntrack_entries >= primaryCTEntries) {
        primaryCTEntries = r.conntrack_entries;
        primaryCTLimit = r.conntrack_limit;
      }
      if (r.role === 'ap' || r.wifi_radio_up >= 0) {
        apRadiosTotal++;
        if (r.wifi_radio_up === 1) apRadiosUp++;
        wifiClientsTotal += r.wifi_clients_count;
      }
    }

    return {
      total: devices.length,
      online,
      offline,
      pending,
      warning,
      guardTotal,
      guardOk,
      guardBad,
      primaryCTEntries,
      primaryCTLimit,
      wifiClientsTotal,
      apRadiosTotal,
      apRadiosUp,
    };
  }, [devices]);

  const switchView = (mode: 'table' | 'cards') => {
    setViewMode(mode);
    localStorage.setItem('pg_network_view', mode);
  };

  const toggleSort = (key: SortKey) => {
    if (sortKey === key) {
      setSortDir((d) => (d === 'asc' ? 'desc' : 'asc'));
    } else {
      setSortKey(key);
      setSortDir(key === 'role' || key === 'name' ? 'asc' : 'desc');
    }
  };

  const filteredDevices = useMemo(() => {
    const q = search.trim().toLowerCase();
    const list = devices.filter((h) => {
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
        case 'role': {
          const rp = rolePriority(resolveRole(a)) - rolePriority(resolveRole(b));
          if (rp !== 0) return rp * mult;
          return a.name.localeCompare(b.name);
        }
        case 'name':
          return a.name.localeCompare(b.name) * mult;
        case 'cpu':
          return ((a.latest?.cpu_pct ?? -1) - (b.latest?.cpu_pct ?? -1)) * mult;
        case 'mem':
          return ((a.latest?.mem_pct ?? -1) - (b.latest?.mem_pct ?? -1)) * mult;
        case 'net': {
          const na = a.status === 'online' ? (a.latest?.net_rx_bps ?? 0) + (a.latest?.net_tx_bps ?? 0) : -1;
          const nb = b.status === 'online' ? (b.latest?.net_rx_bps ?? 0) + (b.latest?.net_tx_bps ?? 0) : -1;
          return (na - nb) * mult;
        }
      }
    });
  }, [devices, search, statusFilter, sortKey, sortDir]);

  const roleLabel = (role: 'gateway' | 'ap' | 'generic') => {
    if (role === 'gateway') return t('router.role.gateway');
    if (role === 'ap') return t('router.role.ap');
    return t('router.role.generic');
  };

  const fleetState =
    stats.total === 0
      ? {
          label: t('network.noDevicesYet'),
          tone: 'muted' as const,
          iconBg: 'bg-[var(--pg-surface-elevated)] text-[var(--pg-text-muted)]',
          text: 'text-[var(--pg-text-secondary)]',
        }
      : stats.offline > 0
        ? {
            label: t('network.deviceOffline', { n: stats.offline }),
            tone: 'danger' as const,
            iconBg: 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)]',
            text: 'text-[var(--pg-danger)]',
          }
        : stats.warning > 0
          ? {
              label: t('network.deviceWarning', { n: stats.warning }),
              tone: 'warn' as const,
              iconBg: 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)]',
              text: 'text-[var(--pg-warn)]',
            }
          : {
              label: t('network.allOperational'),
              tone: 'ok' as const,
              iconBg: 'bg-[var(--pg-ok-soft)] text-[var(--pg-ok)]',
              text: 'text-[var(--pg-text)]',
            };

  const ctWarnPct = Math.min(100, (stats.primaryCTEntries / 4000) * 100);

  const renderAlertPill = (hostId: string) => {
    const hostIncs = incidentsByHost.get(hostId);
    if (!hostIncs || hostIncs.length === 0) return null;
    const first = hostIncs[0];
    const hasCrit = hostIncs.some((i) => i.severity === 'critical');
    return (
      <button
        type="button"
        title={localizeIncidentText(first, locale, true).title}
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
    <Toolbar
      left={
        <>
          <SearchInput
            value={search}
            onChange={setSearch}
            placeholder={t('network.searchPlaceholder')}
            className="w-full sm:w-64"
          />
          <Segmented
            size="md"
            value={statusFilter}
            onChange={setStatusFilter}
            options={[
              { value: 'all', label: `${t('hosts.filterAll')} (${stats.total})` },
              { value: 'online', label: `${t('hosts.filterOnline')} (${stats.online})` },
              { value: 'warning', label: `${t('hosts.filterWarning')} (${stats.warning})` },
              { value: 'offline', label: `${t('hosts.filterOffline')} (${stats.offline + stats.pending})` },
            ]}
          />
        </>
      }
      right={
        !isMobile ? (
          <Segmented
            size="md"
            value={viewMode}
            onChange={switchView}
            options={[
              {
                value: 'table',
                label: (
                  <>
                    <List className="w-3.5 h-3.5" />
                    {t('hosts.viewTable')}
                  </>
                ),
              },
              {
                value: 'cards',
                label: (
                  <>
                    <LayoutGrid className="w-3.5 h-3.5" />
                    {t('hosts.viewCards')}
                  </>
                ),
              },
            ]}
          />
        ) : undefined
      }
    />
  );

  return (
    <div className="max-w-[1380px] mx-auto space-y-5">
      <PageHeader
        compact
        title={t('nav.network')}
        subtitle={t('page.sub.network')}
        actions={
          devices.length > 0 ? (
            <Button variant="primary" size="md" icon={<Plus className="w-3.5 h-3.5" />} onClick={onAddDevice}>
              {t('layout.addNetwork')}
            </Button>
          ) : undefined
        }
      />

      {/* Unified Network Operational Posture Summary Ribbon */}
      <section className="pg-card pg-hero rounded-2xl overflow-hidden">
        <div className="grid grid-cols-1 lg:grid-cols-12 divide-y lg:divide-y-0 lg:divide-x divide-[var(--pg-border-subtle)]">
          <div className="lg:col-span-4 px-5 py-4 flex items-center gap-3.5">
            <div className={`w-9 h-9 rounded-xl shrink-0 flex items-center justify-center ${fleetState.iconBg}`}>
              {fleetState.tone === 'danger' ? (
                <ShieldAlert className="w-4 h-4" />
              ) : fleetState.tone === 'warn' ? (
                <AlertTriangle className="w-4 h-4" />
              ) : fleetState.tone === 'ok' ? (
                <CheckCircle2 className="w-4 h-4" />
              ) : (
                <Router className="w-4 h-4" />
              )}
            </div>
            <div className="min-w-0">
              <div className={`text-[15px] font-semibold tracking-tight leading-snug ${fleetState.text}`}>
                {fleetState.label}
              </div>
              <div className="text-xs text-[var(--pg-text-secondary)] mt-0.5 tabular-nums">
                {t('hosts.onlineRatio', { online: stats.online, total: stats.total })}
                {stats.pending > 0 ? t('hosts.pendingCount', { n: stats.pending }) : ''}
              </div>
            </div>
          </div>

          <div className="lg:col-span-8 grid grid-cols-1 sm:grid-cols-[1.2fr_1fr_0.95fr] divide-y sm:divide-y-0 sm:divide-x divide-[var(--pg-border-subtle)]">
            <div className="px-5 py-4">
              <div className="text-[11px] font-medium text-[var(--pg-text-muted)]">
                {t('network.guardsTitle')}
              </div>
              {stats.guardTotal > 0 ? (
                <>
                  <div
                    className={`text-lg font-semibold tracking-tight tabular-nums mt-1 ${
                      stats.guardBad > 0 ? 'text-[var(--pg-danger)]' : 'text-[var(--pg-ok)]'
                    }`}
                  >
                    {stats.guardBad > 0
                      ? t('network.guardsDegraded', { bad: stats.guardBad })
                      : t('network.guardsAllOk', { ok: stats.guardOk, total: stats.guardTotal })}
                  </div>
                  <div className="text-[11px] text-[var(--pg-text-muted)] mt-1 leading-snug">
                    {t('network.guardsSub')}
                  </div>
                </>
              ) : (
                <div className="text-xs text-[var(--pg-text-secondary)] mt-1.5">{t('network.guardsNone')}</div>
              )}
            </div>

            <div className="px-4 sm:px-5 py-3.5 sm:py-4 min-w-0">
              <div className="text-[11px] font-medium text-[var(--pg-text-muted)] truncate">
                {t('network.conntrackTitle')}
              </div>
              {stats.primaryCTLimit > 0 ? (
                <>
                  <div className="pg-kpi-num font-semibold tracking-tight text-[var(--pg-text)] mt-1">
                    {stats.primaryCTEntries.toLocaleString()}
                  </div>
                  <div className="mt-1.5 h-1 rounded-full bg-[var(--pg-surface-elevated)] overflow-hidden">
                    <div
                      className={`h-full rounded-full ${
                        stats.primaryCTEntries >= 4000
                          ? 'bg-[var(--pg-danger-solid)]'
                          : stats.primaryCTEntries >= 3000
                            ? 'bg-[var(--pg-warn-solid)]'
                            : 'bg-[var(--pg-info-solid)]'
                      }`}
                      style={{ width: `${Math.max(stats.primaryCTEntries > 0 ? 3 : 0, ctWarnPct)}%` }}
                    />
                  </div>
                  <div className="text-[11px] text-[var(--pg-text-muted)] mt-1 tabular-nums truncate">
                    {t('network.conntrackSub', { limit: stats.primaryCTLimit.toLocaleString() })}
                  </div>
                </>
              ) : (
                <div className="pg-kpi-num font-semibold text-[var(--pg-text-muted)] mt-1">—</div>
              )}
            </div>

            <div className="px-4 sm:px-5 py-3.5 sm:py-4 min-w-0">
              <div className="text-[11px] font-medium text-[var(--pg-text-muted)] truncate">
                {t('network.wifiTotalTitle')}
              </div>
              {stats.apRadiosTotal > 0 ? (
                <>
                  <div className="pg-kpi-num font-semibold tracking-tight text-[var(--pg-text)] mt-1">
                    {t('router.clientsUnit', { n: stats.wifiClientsTotal })}
                  </div>
                  <div className="text-[11px] text-[var(--pg-text-muted)] mt-1 tabular-nums truncate">
                    {t('network.wifiTotalSub', { up: stats.apRadiosUp, total: stats.apRadiosTotal })}
                  </div>
                </>
              ) : (
                <div className="text-xs text-[var(--pg-text-secondary)] mt-1.5">{t('network.wifiNone')}</div>
              )}
            </div>
          </div>
        </div>
      </section>

      {/* Empty State */}
      {!loading && devices.length === 0 ? (
        <section className="pg-card rounded-2xl">
          <EmptyState
            icon={<Router className="w-5 h-5" />}
            title={t('network.emptyTitle')}
            description={t('network.emptyDesc')}
            action={
              <Button variant="primary" size="md" icon={<Plus className="w-3.5 h-3.5" />} onClick={onAddDevice}>
                {t('network.addFirst')}
              </Button>
            }
          />
        </section>
      ) : effectiveView === 'table' ? (
        <section className="pg-card rounded-2xl overflow-hidden">
          {toolbar}
          <div className="overflow-x-auto">
            <table className="w-full text-left border-collapse">
              <thead>
                <tr className="border-b border-[var(--pg-border-subtle)] text-[11px] font-medium text-[var(--pg-text-muted)] bg-[var(--pg-canvas)]/35">
                  <th className="py-2.5 pl-4 pr-2.5 whitespace-nowrap">
                    <SortBtn label={t('network.col.device')} active={sortKey === 'role' || sortKey === 'name'} onClick={() => toggleSort('name')} />
                  </th>
                  <th className="py-2.5 px-2.5 whitespace-nowrap">
                    <SortBtn label={t('network.col.cpuSoftirq')} active={sortKey === 'cpu'} onClick={() => toggleSort('cpu')} />
                  </th>
                  <th className="py-2.5 px-2.5 whitespace-nowrap">
                    <SortBtn label={t('network.col.memory')} active={sortKey === 'mem'} onClick={() => toggleSort('mem')} />
                  </th>
                  <th className="py-2.5 px-2.5 whitespace-nowrap">
                    <SortBtn label={t('network.col.throughput')} active={sortKey === 'net'} onClick={() => toggleSort('net')} />
                  </th>
                  <th className="py-2.5 px-2.5 whitespace-nowrap">{t('network.col.status')}</th>
                  <th className="hidden lg:table-cell py-2.5 px-2.5 text-right whitespace-nowrap">{t('network.col.scrape')}</th>
                  <th className="py-2.5 pl-1 pr-3 w-10 sticky right-0 bg-[var(--pg-surface)]/90" />
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--pg-border-subtle)] text-xs">
                {filteredDevices.map((h) => {
                  const isOffline = h.status !== 'online';
                  const role = resolveRole(h);
                  const availBytes = getAvailMemBytes(h);
                  const memTotal = h.latest?.mem_total_bytes || h.mem_total_bytes;
                  const memUsed = h.latest?.mem_used_bytes ?? (memTotal > availBytes ? memTotal - availBytes : 0);

                  return (
                    <tr
                      key={h.id}
                      onClick={() => onSelectDevice(h.id)}
                      className="cursor-pointer hover:bg-[var(--pg-surface-hover)] transition-colors duration-150"
                    >
                      <td className="py-3.5 pl-4 pr-2.5">
                        <div className="flex items-center gap-2.5 min-w-[180px]">
                          <StatusDot status={h.status} health={h.health} />
                          <div className="min-w-0">
                            <div className="font-semibold text-[13px] text-[var(--pg-text)] truncate flex items-center gap-2">
                              <span className={isOffline ? 'text-[var(--pg-text-secondary)]' : ''}>{h.name}</span>
                              <span className="text-[11px] font-medium px-1.5 py-0.5 rounded bg-[var(--pg-surface-elevated)] border border-[var(--pg-border-subtle)] text-[var(--pg-text-secondary)] shrink-0">
                                {roleLabel(role)}
                              </span>
                              {renderAlertPill(h.id)}
                            </div>
                            <div className="text-[11px] text-[var(--pg-text-secondary)] truncate mt-0.5">
                              {h.platform || t('hosts.awaitingAgent')}
                              {h.arch ? ` · ${h.arch}` : ''}
                              {h.ip_addrs[0] ? ` · ${h.ip_addrs[0]}` : ''}
                            </div>
                          </div>
                        </div>
                      </td>

                      <td className="py-3.5 px-2.5">
                        {h.latest ? (
                          <div className="space-y-1">
                            <MetricBar
                              value={h.latest.cpu_pct}
                              sublabel={h.cpu_cores ? `${h.cpu_cores}c` : undefined}
                              compact
                              muted={isOffline}
                            />
                            {h.router && (
                              <div className="text-[11px] text-[var(--pg-text-secondary)] tabular-nums">
                                {t('router.softirqInline', { v: h.router.cpu_softirq_pct.toFixed(1) })}
                              </div>
                            )}
                          </div>
                        ) : (
                          <span className="text-[var(--pg-text-muted)]">—</span>
                        )}
                      </td>

                      <td className="py-3.5 px-2.5">
                        {h.latest && memTotal > 0 ? (
                          <div className="min-w-[132px]">
                            <div className="flex items-baseline justify-between gap-2 text-xs leading-tight mb-1 whitespace-nowrap">
                              <span
                                className={`font-medium tabular-nums ${
                                  isOffline
                                    ? 'text-[var(--pg-text-secondary)]'
                                    : h.latest.mem_pct >= 88
                                      ? 'text-[var(--pg-danger)]'
                                      : h.latest.mem_pct >= 75
                                        ? 'text-[var(--pg-warn)]'
                                        : 'text-[var(--pg-text)]'
                                }`}
                              >
                                {t('router.memAvailShort', { avail: formatBytes(availBytes, 1) })}
                              </span>
                              <span className="text-[11px] text-[var(--pg-text-secondary)] tabular-nums">
                                {h.latest.mem_pct.toFixed(0)}%
                              </span>
                            </div>
                            <div className="h-1.5 w-full rounded-full overflow-hidden bg-[var(--pg-surface-elevated)]">
                              <div
                                className={`h-full rounded-full transition-all duration-300 ${
                                  isOffline
                                    ? 'bg-[var(--pg-text-muted)]/35'
                                    : h.latest.mem_pct >= 88
                                      ? 'bg-[var(--pg-danger-solid)]'
                                      : h.latest.mem_pct >= 75
                                        ? 'bg-[var(--pg-warn-solid)]'
                                        : 'bg-[var(--pg-ok-solid)]'
                                }`}
                                style={{ width: `${Math.min(100, Math.max(h.latest.mem_pct > 0 ? 2 : 0, h.latest.mem_pct))}%` }}
                              />
                            </div>
                            <div className="text-[11px] text-[var(--pg-text-secondary)] tabular-nums mt-1">
                              {formatBytes(memUsed, 0)} / {formatBytes(memTotal, 0)}
                            </div>
                          </div>
                        ) : (
                          <span className="text-[var(--pg-text-muted)]">—</span>
                        )}
                      </td>

                      <td className="py-3.5 px-3 tabular-nums whitespace-nowrap">
                        {h.latest && !isOffline ? (
                          <div className="space-y-0.5 text-[11px] font-medium">
                            <div className="flex items-center gap-1 text-[var(--pg-ok)]">
                              <ArrowDown className="w-3 h-3" />
                              {formatBytesRate(h.latest.net_rx_bps)}
                            </div>
                            <div className="flex items-center gap-1 text-[var(--pg-info)]">
                              <ArrowUp className="w-3 h-3" />
                              {formatBytesRate(h.latest.net_tx_bps)}
                            </div>
                          </div>
                        ) : (
                          <span className="text-[var(--pg-text-muted)]">—</span>
                        )}
                      </td>

                      <td className="py-3.5 px-3 whitespace-nowrap">
                        {h.router?.has_campus_guards ? (
                          <div className="space-y-0.5 text-[11px] tabular-nums">
                            <div className="flex items-center gap-1.5 font-medium">
                              <span
                                className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                                  isOffline
                                    ? 'bg-[var(--pg-text-muted)]/50'
                                    : h.router.guards_ok
                                      ? 'bg-[var(--pg-ok-solid)]'
                                      : 'bg-[var(--pg-danger-solid)]'
                                }`}
                              />
                              <span
                                className={
                                  isOffline
                                    ? 'text-[var(--pg-text-secondary)]'
                                    : h.router.guards_ok
                                      ? 'text-[var(--pg-text)]'
                                      : 'text-[var(--pg-danger)]'
                                }
                              >
                                {h.router.guards_ok ? t('router.guard.okFull') : t('router.guard.degradedFull')}
                              </span>
                            </div>
                            {h.router.conntrack_limit > 0 && (
                              <div
                                className={
                                  !isOffline && h.router.conntrack_entries >= 4000
                                    ? 'text-[var(--pg-warn)] font-medium'
                                    : 'text-[var(--pg-text-secondary)]'
                                }
                              >
                                {t('router.ctShort', { n: h.router.conntrack_entries.toLocaleString() })}
                              </div>
                            )}
                          </div>
                        ) : role === 'ap' && h.router ? (
                          <div className="space-y-0.5 text-[11px] tabular-nums">
                            <div className="flex items-center gap-1.5 font-medium">
                              <span
                                className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                                  isOffline
                                    ? 'bg-[var(--pg-text-muted)]/50'
                                    : h.router.wifi_radio_up === 1
                                      ? 'bg-[var(--pg-ok-solid)]'
                                      : 'bg-[var(--pg-danger-solid)]'
                                }`}
                              />
                              <span className={isOffline ? 'text-[var(--pg-text-secondary)]' : 'text-[var(--pg-text)]'}>
                                {h.router.wifi_radio_up === 1 ? t('router.radio.online') : t('router.radio.offline')}
                              </span>
                            </div>
                            <div className="text-[var(--pg-text-secondary)]">
                              {t('router.clientsUnit', { n: h.router.wifi_clients_count })}
                            </div>
                          </div>
                        ) : h.router?.scrape_error ? (
                          <span className="text-[11px] font-medium text-[var(--pg-danger)]">
                            {t('network.scrapeErr')}
                          </span>
                        ) : (
                          <span className="text-[var(--pg-text-muted)]">—</span>
                        )}
                      </td>

                      <td className="hidden lg:table-cell py-3.5 px-2.5 text-right whitespace-nowrap">
                        <div className="font-mono text-[11px] text-[var(--pg-text-secondary)] tabular-nums">
                          {h.router && h.router.scrape_ms > 0 ? `${h.router.scrape_ms} ms` : t('status.pending')}
                        </div>
                        <div className="text-[11px] text-[var(--pg-text-secondary)] tabular-nums">
                          {formatRelativeTime(h.last_seen_at)}
                        </div>
                      </td>

                      <td className="py-3.5 pl-1 pr-3 text-right whitespace-nowrap sticky right-0 bg-[var(--pg-surface)]/90">
                        {renderRowMoreMenu(h)}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        </section>
      ) : (
        <section className="pg-card rounded-2xl overflow-hidden">
          {toolbar}
          <div className="p-4 grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-4">
            {filteredDevices.map((h) => {
              const isOffline = h.status !== 'online';
              const role = resolveRole(h);
              const availBytes = getAvailMemBytes(h);
              const memTotal = h.latest?.mem_total_bytes || h.mem_total_bytes;

              return (
                <div
                  key={h.id}
                  onClick={() => onSelectDevice(h.id)}
                  className="rounded-xl border border-[var(--pg-border)] bg-[var(--pg-surface-elevated)]/40 hover:bg-[var(--pg-surface-hover)] hover:border-[var(--pg-border-strong)] p-4 cursor-pointer space-y-3.5 transition-colors duration-150"
                >
                  <div className="flex items-start justify-between gap-2">
                    <div className="flex items-center gap-2.5 min-w-0">
                      <StatusDot status={h.status} health={h.health} />
                      <div className="min-w-0">
                        <div className="text-sm font-semibold truncate flex items-center gap-1.5">
                          <span className={isOffline ? 'text-[var(--pg-text-secondary)]' : 'text-[var(--pg-text)]'}>
                            {h.name}
                          </span>
                          <span className="text-[11px] font-medium px-1.5 py-0.5 rounded-full bg-[var(--pg-surface)] border border-[var(--pg-border-subtle)] text-[var(--pg-text-secondary)] shrink-0">
                            {roleLabel(role)}
                          </span>
                          {renderAlertPill(h.id)}
                        </div>
                        <div className="text-[11px] text-[var(--pg-text-secondary)] truncate">
                          {h.platform || t('status.pending')}
                          {h.ip_addrs[0] ? ` · ${h.ip_addrs[0]}` : ''}
                        </div>
                      </div>
                    </div>
                    <div className="flex items-center gap-1 shrink-0">
                      <span className="text-[11px] font-mono text-[var(--pg-text-muted)] tabular-nums">
                        {h.router && h.router.scrape_ms > 0 ? `${h.router.scrape_ms} ms` : formatRelativeTime(h.last_seen_at)}
                      </span>
                      {renderRowMoreMenu(h)}
                    </div>
                  </div>

                  {h.latest ? (
                    <>
                      <div className="grid grid-cols-3 gap-3">
                        <MetricBar
                          value={h.latest.cpu_pct}
                          label={`CPU ${h.latest.cpu_pct.toFixed(0)}%`}
                          sublabel={h.router ? `SI ${h.router.cpu_softirq_pct.toFixed(0)}%` : undefined}
                          compact
                          muted={isOffline}
                        />
                        <MetricBar
                          value={h.latest.mem_pct}
                          label={memTotal > 0 ? formatBytes(availBytes, 0) : `${h.latest.mem_pct.toFixed(0)}%`}
                          sublabel={`${h.latest.mem_pct.toFixed(0)}%`}
                          compact
                          muted={isOffline}
                        />
                        {h.router?.has_campus_guards ? (
                          <div className="flex flex-col justify-center text-[11px] tabular-nums">
                            <span className="inline-flex items-center gap-1.5 font-medium text-[var(--pg-text)]">
                              <span
                                className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                                  isOffline
                                    ? 'bg-[var(--pg-text-muted)]/50'
                                    : h.router.guards_ok
                                      ? 'bg-[var(--pg-ok-solid)]'
                                      : 'bg-[var(--pg-danger-solid)]'
                                }`}
                              />
                              <span className="truncate">
                                {h.router.guards_ok ? t('router.guard.okFull') : t('router.guard.degradedFull')}
                              </span>
                            </span>
                            <span className="text-[11px] text-[var(--pg-text-secondary)] mt-0.5">
                              {t('router.ctShort', { n: h.router.conntrack_entries.toLocaleString() })}
                            </span>
                          </div>
                        ) : role === 'ap' && h.router ? (
                          <div className="flex flex-col justify-center text-[11px] tabular-nums">
                            <span className="inline-flex items-center gap-1.5 font-medium text-[var(--pg-text)]">
                              <span
                                className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                                  isOffline
                                    ? 'bg-[var(--pg-text-muted)]/50'
                                    : h.router.wifi_radio_up === 1
                                      ? 'bg-[var(--pg-ok-solid)]'
                                      : 'bg-[var(--pg-danger-solid)]'
                                }`}
                              />
                              <span className="truncate">
                                {h.router.wifi_radio_up === 1 ? t('router.radio.online') : t('router.radio.offline')}
                              </span>
                            </span>
                            <span className="text-[11px] text-[var(--pg-text-secondary)] mt-0.5">
                              {t('router.clientsUnit', { n: h.router.wifi_clients_count })}
                            </span>
                          </div>
                        ) : (
                          <div className="flex flex-col justify-center text-[11px] text-[var(--pg-text-muted)]">
                            <span>—</span>
                          </div>
                        )}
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
                        <span className="text-[var(--pg-text-secondary)]">{formatRelativeTime(h.last_seen_at)}</span>
                      </div>
                    </>
                  ) : (
                    <div className="py-3 text-xs text-[var(--pg-text-secondary)] text-center rounded-lg bg-[var(--pg-surface-elevated)]/60">
                      {t('network.waitingScrape')}
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        </section>
      )}

      {settingsDevice && (
        <HostSettingsModal
          host={settingsDevice}
          onClose={() => setSettingsDevice(null)}
          onUpdated={onChanged}
          onDeleted={() => {
            setSettingsDevice(null);
            onChanged();
          }}
        />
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
