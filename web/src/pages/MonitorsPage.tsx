import { useMemo, useState } from 'react';
import {
  AlertTriangle,
  CheckCircle2,
  Globe,
  Lock,
  Network,
  Pause,
  Play,
  Plus,
  RefreshCw,
  Search,
  ShieldAlert,
  ShieldCheck,
} from 'lucide-react';
import { api } from '../api/client';
import { HeartbeatBar } from '../components/HeartbeatBar';
import { useI18n } from '../i18n';
import { localizeIncidentText } from '../i18n/incidentText';
import type {
  Incident,
  MonitorListItem,
  MonitorsSummary,
  MonitorStatus,
  MonitorType,
} from '../types/monitor';

interface MonitorsPageProps {
  summary: MonitorsSummary;
  monitors: MonitorListItem[];
  activeIncidents: Incident[];
  loading: boolean;
  onSelectMonitor: (id: string) => void;
  onSelectIncident: (id: string) => void;
  onAddMonitor: () => void;
  onRefresh: () => void;
}

export function MonitorsPage({
  summary,
  monitors,
  activeIncidents,
  loading,
  onSelectMonitor,
  onSelectIncident,
  onAddMonitor,
  onRefresh,
}: MonitorsPageProps) {
  const { locale, t, formatRelativeTime, statusLabel } = useI18n();
  const [search, setSearch] = useState('');
  const [typeFilter, setTypeFilter] = useState<'all' | MonitorType>('all');
  const [statusFilter, setStatusFilter] = useState<'all' | MonitorStatus>('all');
  const [groupFilter, setGroupFilter] = useState<string>('all');
  const [busyId, setBusyId] = useState<string | null>(null);

  const incidentsByMonitor = useMemo(() => {
    const map = new Map<string, Incident[]>();
    for (const inc of activeIncidents) {
      if (inc.entity_type !== 'probe') continue;
      const list = map.get(inc.entity_id) ?? [];
      list.push(inc);
      map.set(inc.entity_id, list);
    }
    return map;
  }, [activeIncidents]);

  const groups = useMemo(() => {
    const set = new Set<string>();
    for (const m of monitors) {
      if (m.group_name) set.add(m.group_name);
    }
    return Array.from(set).sort();
  }, [monitors]);

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    return monitors.filter((m) => {
      if (typeFilter !== 'all' && m.type !== typeFilter) return false;
      if (statusFilter !== 'all' && m.status !== statusFilter) return false;
      if (groupFilter !== 'all' && m.group_name !== groupFilter) return false;
      if (!q) return true;
      return (
        m.name.toLowerCase().includes(q) ||
        m.target.toLowerCase().includes(q) ||
        m.group_name.toLowerCase().includes(q) ||
        m.tls_issuer.toLowerCase().includes(q)
      );
    });
  }, [monitors, search, typeFilter, statusFilter, groupFilter]);

  const overallState =
    summary.total === 0
      ? {
          label: t('monitors.noMonitorsYet'),
          tone: 'muted' as const,
          iconBg: 'bg-[var(--pg-surface-elevated)] text-[var(--pg-text-muted)]',
          text: 'text-[var(--pg-text-secondary)]',
        }
      : summary.down > 0
        ? {
            label: t('monitors.downCount', { n: summary.down }),
            tone: 'danger' as const,
            iconBg: 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)]',
            text: 'text-[var(--pg-danger)]',
          }
        : summary.degraded > 0
          ? {
              label: t('monitors.degradedCount', { n: summary.degraded }),
              tone: 'warn' as const,
              iconBg: 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)]',
              text: 'text-[var(--pg-warn)]',
            }
          : summary.paused === summary.total
            ? {
                label: t('monitors.allPaused'),
                tone: 'paused' as const,
                iconBg: 'bg-[var(--pg-surface-elevated)] text-[var(--pg-text-secondary)]',
                text: 'text-[var(--pg-text)]',
              }
            : {
                label: t('monitors.allHealthy'),
                tone: 'ok' as const,
                iconBg: 'bg-[var(--pg-ok-soft)] text-[var(--pg-ok)]',
                text: 'text-[var(--pg-text)]',
              };

  const handleQuickCheck = async (e: React.MouseEvent, id: string) => {
    e.stopPropagation();
    setBusyId(id);
    try {
      await api.checkMonitorNow(id);
      onRefresh();
    } finally {
      setBusyId(null);
    }
  };

  const handleTogglePause = async (e: React.MouseEvent, m: MonitorListItem) => {
    e.stopPropagation();
    setBusyId(m.id);
    try {
      await api.updateMonitor(m.id, { enabled: !m.enabled });
      onRefresh();
    } finally {
      setBusyId(null);
    }
  };

  const statusMeta = (st: MonitorStatus) => {
    switch (st) {
      case 'up':
        return {
          dot: 'bg-[var(--pg-ok-solid)]',
          badge: 'text-[var(--pg-ok)] bg-[var(--pg-ok-soft)] border-[var(--pg-ok-border)]',
          label: statusLabel('up'),
        };
      case 'degraded':
        return {
          dot: 'bg-[var(--pg-warn-solid)]',
          badge: 'text-[var(--pg-warn)] bg-[var(--pg-warn-soft)] border-[var(--pg-warn-border)]',
          label: statusLabel('degraded'),
        };
      case 'down':
        return {
          dot: 'bg-[var(--pg-danger-solid)]',
          badge: 'text-[var(--pg-danger)] bg-[var(--pg-danger-soft)] border-[var(--pg-danger-border)]',
          label: statusLabel('down'),
        };
      case 'paused':
        return {
          dot: 'bg-[var(--pg-text-muted)]/50',
          badge: 'text-[var(--pg-text-secondary)] bg-[var(--pg-surface-elevated)] border-[var(--pg-border)]',
          label: statusLabel('paused'),
        };
      default:
        return {
          dot: 'bg-[var(--pg-info-solid)]',
          badge: 'text-[var(--pg-info)] bg-[var(--pg-info-soft)] border-[var(--pg-info-border)]',
          label: statusLabel('pending'),
        };
    }
  };

  const typeIcon = (typ: MonitorType) => {
    if (typ === 'tcp') return <Network className="w-3.5 h-3.5" />;
    if (typ === 'tls') return <Lock className="w-3.5 h-3.5" />;
    return <Globe className="w-3.5 h-3.5" />;
  };

  const proxyBadge = (m: MonitorListItem) => {
    if (m.has_proxy) {
      return m.proxy_scheme.toUpperCase() || 'PROXY';
    }
    if (m.use_default_proxy) {
      return t('monitors.defaultProxy');
    }
    return null;
  };

  const renderTLSBadge = (m: MonitorListItem) => {
    if (!m.tls_expiry_at) return null;
    const warnDays = m.config?.cert_warn_days || 14;
    const expired = m.tls_days_left <= 0;
    const warning = !expired && m.tls_days_left <= warnDays;
    const cls = expired
      ? 'text-[var(--pg-danger)] bg-[var(--pg-danger-soft)] border-[var(--pg-danger-border)]'
      : warning
        ? 'text-[var(--pg-warn)] bg-[var(--pg-warn-soft)] border-[var(--pg-warn-border)]'
        : 'text-[var(--pg-ok)] bg-[var(--pg-ok-soft)] border-[var(--pg-ok-border)]';
    return (
      <span
        title={t('monitors.tlsTooltip', {
          issuer: m.tls_issuer || '—',
          subject: m.tls_subject || '—',
          verify: m.tls_verified ? t('monitors.chainVerified') : t('monitors.skipVerifySelfSigned'),
        })}
        className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-md border text-[11px] font-mono tabular-nums whitespace-nowrap ${cls}`}
      >
        {m.tls_verified ? (
          <ShieldCheck className="w-3 h-3 shrink-0" />
        ) : (
          <ShieldAlert className="w-3 h-3 shrink-0" />
        )}
        {expired ? statusLabel('expired') : `${m.tls_days_left}d`}
      </span>
    );
  };

  return (
    <div className="max-w-[1380px] mx-auto space-y-5">
      {/* Unified Operational Posture Summary Ribbon */}
      <section className="pg-card pg-hero rounded-2xl overflow-hidden">
        <div className="grid grid-cols-1 lg:grid-cols-12 divide-y lg:divide-y-0 lg:divide-x divide-[var(--pg-border-subtle)]">
          <div className="lg:col-span-5 px-5 py-4 flex items-center gap-3.5">
            <div className={`w-9 h-9 rounded-xl shrink-0 flex items-center justify-center ${overallState.iconBg}`}>
              {overallState.tone === 'danger' ? (
                <ShieldAlert className="w-4 h-4" />
              ) : overallState.tone === 'warn' ? (
                <AlertTriangle className="w-4 h-4" />
              ) : overallState.tone === 'ok' ? (
                <CheckCircle2 className="w-4 h-4" />
              ) : overallState.tone === 'paused' ? (
                <Pause className="w-4 h-4" />
              ) : (
                <Globe className="w-4 h-4" />
              )}
            </div>
            <div className="min-w-0">
              <div className={`text-[15px] font-semibold tracking-tight leading-snug ${overallState.text}`}>
                {overallState.label}
              </div>
              <div className="text-xs text-[var(--pg-text-secondary)] mt-0.5 tabular-nums">
                {t('monitors.upRatio', { up: summary.up, total: summary.total })}
                {summary.paused > 0 ? t('monitors.pausedCount', { n: summary.paused }) : ''}
              </div>
            </div>
          </div>

          <div className="lg:col-span-7 grid grid-cols-3 divide-x divide-[var(--pg-border-subtle)]">
            <div className="px-5 py-4">
              <div className="text-[11px] font-medium text-[var(--pg-text-muted)]">
                {t('monitors.uptime24h')}
              </div>
              <div className="text-[30px] font-semibold tracking-tight tabular-nums text-[var(--pg-text)] mt-1 leading-tight">
                {summary.total > 0 ? `${summary.uptime_24h.toFixed(2)}%` : '—'}
              </div>
              <div className="mt-2 h-1 rounded-full bg-[var(--pg-surface-elevated)] overflow-hidden">
                <div
                  className={`h-full rounded-full ${
                    summary.uptime_24h >= 99
                      ? 'bg-[var(--pg-ok-solid)]'
                      : summary.uptime_24h >= 95
                        ? 'bg-[var(--pg-warn-solid)]'
                        : 'bg-[var(--pg-danger-solid)]'
                  }`}
                  style={{ width: `${summary.total > 0 ? Math.min(100, Math.max(2, summary.uptime_24h)) : 0}%` }}
                />
              </div>
            </div>

            <div className="px-5 py-4">
              <div className="text-[11px] font-medium text-[var(--pg-text-muted)]">
                {t('monitors.avgLatency')}
              </div>
              <div className="text-[30px] font-semibold tracking-tight tabular-nums text-[var(--pg-text)] mt-1 leading-tight">
                {summary.avg_latency_ms > 0 ? `${Math.round(summary.avg_latency_ms)} ms` : '—'}
              </div>
              <div className="text-[11px] text-[var(--pg-text-muted)] mt-1 truncate">
                {t('monitors.acrossActive')}
              </div>
            </div>

            <div className="px-5 py-4">
              <div className="text-[11px] font-medium text-[var(--pg-text-muted)]">
                {t('monitors.sslAlerts')}
              </div>
              <div
                className={`text-[30px] font-semibold tracking-tight tabular-nums mt-1 leading-tight ${
                  summary.expiring_certs > 0 ? 'text-[var(--pg-warn)]' : 'text-[var(--pg-text)]'
                }`}
              >
                {summary.expiring_certs}
              </div>
              <div className="text-[11px] text-[var(--pg-text-muted)] mt-1 truncate">
                {t('monitors.expiringOrExpired')}
              </div>
            </div>
          </div>
        </div>
      </section>

      {/* Unified Filter Toolbar + Monitor List Container */}
      <section className="pg-card rounded-2xl overflow-hidden">
        <div className="px-4 py-2.5 border-b border-[var(--pg-border-subtle)] flex flex-wrap items-center justify-between gap-2.5">
          <div className="flex flex-wrap items-center gap-2.5 flex-1 min-w-[240px]">
            <div className="relative flex-1 max-w-xs">
              <Search className="w-3.5 h-3.5 text-[var(--pg-text-muted)] absolute left-3 top-1/2 -translate-y-1/2" />
              <input
                type="text"
                value={search}
                onChange={(e) => setSearch(e.target.value)}
                placeholder={t('monitors.searchPlaceholder')}
                className="pg-input w-full rounded-lg pl-8 pr-3 py-1.5 text-xs"
              />
            </div>

            <div className="inline-flex items-center gap-0.5 rounded-lg bg-[var(--pg-canvas)]/75 p-0.5 text-xs">
              {(['all', 'http', 'tcp', 'tls'] as const).map((typ) => (
                <button
                  key={typ}
                  onClick={() => setTypeFilter(typ)}
                  className={`px-2.5 py-1 rounded-md transition-colors duration-150 whitespace-nowrap ${
                    typeFilter === typ
                      ? 'bg-[var(--pg-surface)] text-[var(--pg-text)] font-medium shadow-xs'
                      : 'text-[var(--pg-text-muted)] hover:text-[var(--pg-text-secondary)]'
                  }`}
                >
                  {typ === 'all' ? t('common.all') : typ.toUpperCase()}
                </button>
              ))}
            </div>

            <div className="inline-flex items-center gap-0.5 rounded-lg bg-[var(--pg-canvas)]/75 p-0.5 text-xs overflow-x-auto">
              {(['all', 'up', 'degraded', 'down', 'paused'] as const).map((s) => (
                <button
                  key={s}
                  onClick={() => setStatusFilter(s)}
                  className={`px-2.5 py-1 rounded-md transition-colors duration-150 whitespace-nowrap ${
                    statusFilter === s
                      ? 'bg-[var(--pg-surface)] text-[var(--pg-text)] font-medium shadow-xs'
                      : 'text-[var(--pg-text-muted)] hover:text-[var(--pg-text-secondary)]'
                  }`}
                >
                  {s === 'all' ? t('common.all') : statusLabel(s)}
                </button>
              ))}
            </div>

            {groups.length > 0 && (
              <select
                value={groupFilter}
                onChange={(e) => setGroupFilter(e.target.value)}
                className="pg-input rounded-lg px-2.5 py-1.5 text-xs"
              >
                <option value="all">{t('monitors.allGroups')}</option>
                {groups.map((g) => (
                  <option key={g} value={g}>
                    {g}
                  </option>
                ))}
              </select>
            )}
          </div>
        </div>

        {loading ? (
          <div className="p-12 text-center text-xs text-[var(--pg-text-muted)]">
            {t('monitors.loading')}
          </div>
        ) : monitors.length === 0 ? (
          <div className="p-12 text-center space-y-3">
            <div className="w-11 h-11 rounded-2xl bg-[var(--pg-accent-soft)] border border-[var(--pg-accent-border)] text-[var(--pg-accent)] flex items-center justify-center mx-auto">
              <Globe className="w-5 h-5" />
            </div>
            <div className="text-sm font-semibold text-[var(--pg-text)]">{t('monitors.emptyTitle')}</div>
            <p className="text-xs text-[var(--pg-text-muted)] max-w-md mx-auto">
              {t('monitors.emptyDesc')}
            </p>
            <button
              onClick={onAddMonitor}
              className="pg-btn-primary inline-flex items-center gap-1.5 px-4 py-2 rounded-lg text-xs font-semibold whitespace-nowrap"
            >
              <Plus className="w-3.5 h-3.5" /> {t('monitors.addFirst')}
            </button>
          </div>
        ) : filtered.length === 0 ? (
          <div className="p-10 text-center text-xs text-[var(--pg-text-muted)]">
            {t('monitors.noMatch')}
          </div>
        ) : (
          <div className="divide-y divide-[var(--pg-border-subtle)]">
            {filtered.map((m) => {
              const st = statusMeta(m.status);
              const pBadge = proxyBadge(m);
              const isBusy = busyId === m.id;
              return (
                <div
                  key={m.id}
                  onClick={() => onSelectMonitor(m.id)}
                  className="px-5 py-3.5 hover:bg-[var(--pg-surface-hover)] cursor-pointer transition-colors duration-150 flex flex-col lg:flex-row lg:items-center gap-3.5"
                >
                  {/* Left: Identity */}
                  <div className="min-w-0 lg:w-[245px] xl:w-[290px] shrink-0">
                    <div className="flex items-center gap-2">
                      <span className={`w-2 h-2 rounded-full shrink-0 ${st.dot}`} />
                      <span className="text-[13.5px] font-semibold text-[var(--pg-text)] truncate">
                        {m.name}
                      </span>
                      {(() => {
                        const monIncs = incidentsByMonitor.get(m.id);
                        if (!monIncs || monIncs.length === 0) return null;
                        const first = monIncs[0];
                        const hasCrit = monIncs.some((i) => i.severity === 'critical');
                        return (
                          <button
                            type="button"
                            title={localizeIncidentText(first, locale).title}
                            onClick={(e) => {
                              e.stopPropagation();
                              onSelectIncident(first.id);
                            }}
                            className={`inline-flex items-center gap-1 px-1.5 py-0.5 rounded text-[11px] font-medium shrink-0 whitespace-nowrap ${
                              hasCrit
                                ? 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)] border border-[var(--pg-danger-border)]'
                                : 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)] border border-[var(--pg-warn-border)]'
                            }`}
                          >
                            <AlertTriangle className="w-2.5 h-2.5" />
                            {monIncs.length > 1 ? t('common.alertsCount', { n: monIncs.length }) : t('common.alert')}
                          </button>
                        );
                      })()}
                      <span className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-[var(--pg-surface-elevated)] text-[11px] font-mono uppercase text-[var(--pg-text-secondary)] shrink-0">
                        {typeIcon(m.type)}
                        {m.type}
                      </span>
                      {pBadge && (
                        <span
                          title={m.proxy_display || 'PG_DEFAULT_PROXY_URL'}
                          className="px-1.5 py-0.5 rounded bg-[var(--pg-info-soft)] border border-[var(--pg-info-border)] text-[11px] font-mono text-[var(--pg-info)] shrink-0 whitespace-nowrap"
                        >
                          {pBadge}
                        </span>
                      )}
                    </div>
                    <div className="flex items-center gap-2 mt-1 text-[11px] text-[var(--pg-text-secondary)]">
                      <span className="font-mono truncate">{m.target}</span>
                      {m.group_name && (
                        <span className="shrink-0 px-1.5 py-0.5 rounded bg-[var(--pg-surface-elevated)] text-[11px] text-[var(--pg-text-secondary)]">
                          {m.group_name}
                        </span>
                      )}
                    </div>
                    {m.last_error && m.status !== 'up' && (
                      <div className="text-[11px] text-[var(--pg-danger)] truncate mt-0.5 font-mono">
                        {m.last_error}
                      </div>
                    )}
                  </div>

                  {/* Middle: 48-tick Heartbeat Bar */}
                  <div className="flex-1 min-w-[160px]">
                    <HeartbeatBar checks={m.recent_checks} slots={48} compact />
                    <div className="flex items-center justify-between mt-1 text-[11px] text-[var(--pg-text-secondary)] font-mono tabular-nums">
                      <span>{t('monitors.everySec', { sec: m.interval_sec })}</span>
                      <span>{m.last_check_at ? formatRelativeTime(m.last_check_at) : t('monitors.notChecked')}</span>
                    </div>
                  </div>

                  {/* Right: Metrics & Actions */}
                  <div className="flex items-center justify-between lg:justify-end gap-2.5 shrink-0">
                    <div className="flex items-center gap-2.5">
                      {renderTLSBadge(m)}
                      <div className="text-right w-14">
                        <div className="text-xs font-semibold tabular-nums text-[var(--pg-text)]">
                          {m.checks_24h > 0 ? `${m.uptime_24h.toFixed(1)}%` : '—'}
                        </div>
                        <div className="text-[11px] text-[var(--pg-text-muted)]">24h</div>
                      </div>
                      <div className="text-right w-14">
                        <div className="text-xs font-mono tabular-nums text-[var(--pg-text)]">
                          {m.last_check_at ? `${m.last_latency_ms}ms` : '—'}
                        </div>
                        <div className="text-[11px] text-[var(--pg-text-secondary)]">
                          {m.last_status_code ? `HTTP ${m.last_status_code}` : t('monitors.latency')}
                        </div>
                      </div>
                      <span className={`px-2 py-0.5 rounded-md border text-[11px] font-medium whitespace-nowrap ${st.badge}`}>
                        {st.label}
                      </span>
                    </div>

                    <div className="flex items-center gap-1 pl-2 border-l border-[var(--pg-border-subtle)]">
                      <button
                        onClick={(e) => handleQuickCheck(e, m.id)}
                        disabled={isBusy}
                        title={t('monitors.checkNow')}
                        className="p-1.5 rounded-lg text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-elevated)] disabled:opacity-40 transition-colors duration-150"
                      >
                        <RefreshCw className={`w-3.5 h-3.5 ${isBusy ? 'animate-spin' : ''}`} />
                      </button>
                      <button
                        onClick={(e) => handleTogglePause(e, m)}
                        disabled={isBusy}
                        title={m.enabled ? t('monitors.pause') : t('monitors.resume')}
                        className="p-1.5 rounded-lg text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-elevated)] disabled:opacity-40 transition-colors duration-150"
                      >
                        {m.enabled ? (
                          <Pause className="w-3.5 h-3.5" />
                        ) : (
                          <Play className="w-3.5 h-3.5 text-[var(--pg-ok)]" />
                        )}
                      </button>
                    </div>
                  </div>
                </div>
              );
            })}
          </div>
        )}
      </section>
    </div>
  );
}
