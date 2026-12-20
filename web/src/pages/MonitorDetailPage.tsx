import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  AlertTriangle,
  ArrowLeft,
  Edit3,
  Pause,
  Play,
  RefreshCw,
  ShieldAlert,
  ShieldCheck,
  Trash2,
} from 'lucide-react';
import { api, formatClock } from '../api/client';
import { HeartbeatBar } from '../components/HeartbeatBar';
import { MonitorFormModal } from '../components/MonitorFormModal';
import { QuickMuteMenu } from '../components/QuickMuteMenu';
import { ChartSyncProvider, SyncChart } from '../components/SyncChart';
import { useI18n } from '../i18n';
import { localizeIncidentText } from '../i18n/incidentText';
import type {
  Incident,
  MonitorDetailResponse,
  MonitorResult,
  MonitorTimeRange,
  Silence,
} from '../types/monitor';

interface MonitorDetailPageProps {
  monitorId: string;
  liveTick: number;
  activeIncidents: Incident[];
  activeSilences: Silence[];
  onBack: () => void;
  onSelectIncident: (id: string) => void;
  onChanged: () => void;
  onAlertsChanged: () => void;
}

const RANGES: MonitorTimeRange[] = ['1h', '6h', '24h', '7d', '30d'];

export function MonitorDetailPage({
  monitorId,
  liveTick,
  activeIncidents,
  activeSilences,
  onBack,
  onSelectIncident,
  onChanged,
  onAlertsChanged,
}: MonitorDetailPageProps) {
  const { locale, t, formatRelativeTime, statusLabel } = useI18n();
  const [detail, setDetail] = useState<MonitorDetailResponse | null>(null);
  const [results, setResults] = useState<MonitorResult[]>([]);
  const [range, setRange] = useState<MonitorTimeRange>('24h');
  const [failuresOnly, setFailuresOnly] = useState(false);
  const [loading, setLoading] = useState(true);
  const [checking, setChecking] = useState(false);
  const [showEdit, setShowEdit] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [error, setError] = useState('');

  const loadDetail = useCallback(async () => {
    try {
      const [d, r] = await Promise.all([
        api.getMonitor(monitorId),
        api.getMonitorResults(monitorId, range),
      ]);
      setDetail(d);
      setResults(r.results ?? []);
      setError('');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load monitor');
    } finally {
      setLoading(false);
    }
  }, [monitorId, range]);

  useEffect(() => {
    loadDetail();
  }, [loadDetail, liveTick]);

  const handleCheckNow = async () => {
    setChecking(true);
    try {
      await api.checkMonitorNow(monitorId);
      await loadDetail();
      onChanged();
    } finally {
      setChecking(false);
    }
  };

  const handleTogglePause = async () => {
    if (!detail) return;
    await api.updateMonitor(monitorId, { enabled: !detail.monitor.enabled });
    await loadDetail();
    onChanged();
  };

  const handleDelete = async () => {
    await api.deleteMonitor(monitorId);
    onChanged();
    onBack();
  };

  const latencySeries = useMemo(() => {
    return [
      {
        key: 'latency',
        label: t('monitors.latency'),
        color: 'var(--pg-chart-2)',
        fill: true,
        values: results.map((r) => ({ ts: r.ts, v: r.latency_ms })),
      },
    ];
  }, [results, t]);

  const tableRows = useMemo(() => {
    const rev = [...results].reverse();
    return (failuresOnly ? rev.filter((r) => !r.ok || r.status !== 'up') : rev).slice(0, 100);
  }, [results, failuresOnly]);

  if (loading) {
    return (
      <div className="max-w-[1360px] mx-auto pg-card rounded-2xl p-10 text-center text-xs text-[var(--pg-text-secondary)]">
        {t('monDetail.loading')}
      </div>
    );
  }

  if (error || !detail) {
    return (
      <div className="max-w-[1360px] mx-auto space-y-4">
        <button
          onClick={onBack}
          className="inline-flex items-center gap-1.5 text-xs text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] transition-colors duration-150"
        >
          <ArrowLeft className="w-3.5 h-3.5" /> {t('monDetail.back')}
        </button>
        <div className="pg-card rounded-2xl p-8 text-center text-xs text-[var(--pg-danger)]">
          {error || t('monDetail.notFound')}
        </div>
      </div>
    );
  }

  const { monitor: m, stats, recent_checks } = detail;
  const statusBadge =
    m.status === 'up'
      ? 'bg-[var(--pg-ok-soft)] text-[var(--pg-ok)] border-[var(--pg-ok-border)]'
      : m.status === 'degraded'
        ? 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)] border-[var(--pg-warn-border)]'
        : m.status === 'down'
          ? 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)] border-[var(--pg-danger-border)]'
          : 'bg-[var(--pg-surface-elevated)] text-[var(--pg-text-secondary)] border-[var(--pg-border)]';

  const expiryDateStr = m.tls_expiry_at
    ? new Date(m.tls_expiry_at * 1000).toLocaleDateString(locale, {
        year: 'numeric',
        month: 'short',
        day: 'numeric',
      })
    : '';

  return (
    <div className="max-w-[1360px] mx-auto space-y-5">
      {/* Header */}
      <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
        <div className="space-y-1 min-w-0">
          <button
            onClick={onBack}
            className="inline-flex items-center gap-1 text-xs text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] transition-colors duration-150"
          >
            <ArrowLeft className="w-3.5 h-3.5" /> {t('monDetail.back')}
          </button>
          <div className="flex flex-wrap items-center gap-2.5">
            <h1 className="text-lg font-semibold tracking-tight text-[var(--pg-text)] truncate">{m.name}</h1>
            <span className={`px-2 py-0.5 rounded-md border text-xs font-medium whitespace-nowrap ${statusBadge}`}>
              {statusLabel(m.status)}
            </span>
            <span className="px-2 py-0.5 rounded bg-[var(--pg-surface-elevated)] text-[11px] font-mono uppercase text-[var(--pg-text-secondary)]">
              {m.type}
            </span>
            {m.has_proxy && (
              <span className="px-2 py-0.5 rounded bg-[var(--pg-info-soft)] border border-[var(--pg-info-border)] text-[11px] font-mono text-[var(--pg-info)]">
                {m.proxy_display}
              </span>
            )}
            {!m.has_proxy && m.use_default_proxy && (
              <span className="px-2 py-0.5 rounded bg-[var(--pg-info-soft)] border border-[var(--pg-info-border)] text-[11px] font-mono text-[var(--pg-info)]">
                {t('monitors.defaultProxy')}
                {detail.default_proxy_display ? ` · ${detail.default_proxy_display}` : ''}
              </span>
            )}
          </div>
          <div className="text-xs font-mono text-[var(--pg-text-secondary)] truncate">
            {t('monDetail.metaLine', {
              target: m.target,
              interval: m.interval_sec,
              timeout: m.timeout_sec,
              retries: m.retry_count,
              fail: m.failure_threshold,
            })}
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2 shrink-0">
          <QuickMuteMenu
            entityType="probe"
            entityId={m.id}
            entityName={m.name}
            activeSilence={activeSilences.find(
              (s) =>
                (s.entity_type === '' && s.entity_id === '') ||
                (s.entity_type === 'probe' && (s.entity_id === '' || s.entity_id === m.id)),
            )}
            onChanged={onAlertsChanged}
          />
          <button
            onClick={handleCheckNow}
            disabled={checking}
            className="px-3 py-1.5 rounded-lg border border-[var(--pg-border-strong)] bg-[var(--pg-surface)] text-xs font-medium text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)] flex items-center gap-1.5 transition-colors duration-150 whitespace-nowrap"
          >
            <RefreshCw className={`w-3.5 h-3.5 ${checking ? 'animate-spin' : ''}`} />
            {t('monDetail.checkNow')}
          </button>
          <button
            onClick={handleTogglePause}
            className="px-3 py-1.5 rounded-lg border border-[var(--pg-border)] bg-[var(--pg-surface)] text-xs font-medium text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)] flex items-center gap-1.5 transition-colors duration-150 whitespace-nowrap"
          >
            {m.enabled ? <Pause className="w-3.5 h-3.5" /> : <Play className="w-3.5 h-3.5 text-[var(--pg-ok)]" />}
            {m.enabled ? t('monDetail.pause') : t('monDetail.resume')}
          </button>
          <button
            onClick={() => setShowEdit(true)}
            className="px-3 py-1.5 rounded-lg border border-[var(--pg-border)] bg-[var(--pg-surface)] text-xs font-medium text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)] flex items-center gap-1.5 transition-colors duration-150 whitespace-nowrap"
          >
            <Edit3 className="w-3.5 h-3.5" /> {t('common.edit')}
          </button>
          {!confirmDelete ? (
            <button
              onClick={() => setConfirmDelete(true)}
              className="p-1.5 rounded-lg border border-[var(--pg-border)] bg-[var(--pg-surface)] text-[var(--pg-text-muted)] hover:text-[var(--pg-danger)] hover:border-[var(--pg-danger-border)] transition-colors duration-150"
              title={t('common.delete')}
            >
              <Trash2 className="w-3.5 h-3.5" />
            </button>
          ) : (
            <div className="flex items-center gap-1.5">
              <button
                onClick={handleDelete}
                className="px-2.5 py-1.5 rounded-lg bg-[var(--pg-danger-solid)] text-[var(--pg-danger-fg)] text-xs font-semibold whitespace-nowrap"
              >
                {t('common.confirmDelete')}
              </button>
              <button
                onClick={() => setConfirmDelete(false)}
                className="text-xs text-[var(--pg-text-muted)] px-1.5"
              >
                {t('common.cancel')}
              </button>
            </div>
          )}
        </div>
      </div>

      {/* Active Incidents Strip */}
      {(() => {
        const monIncs = activeIncidents.filter(
          (i) => i.entity_type === 'probe' && i.entity_id === m.id,
        );
        if (monIncs.length === 0) return null;
        return (
          <div className="space-y-1.5">
            {monIncs.map((inc) => {
              const loc = localizeIncidentText(inc, locale);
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

      {/* Unified KPI Summary Ribbon */}
      <section className="pg-card rounded-2xl overflow-hidden">
        <div className="grid grid-cols-2 lg:grid-cols-4 divide-y lg:divide-y-0 lg:divide-x divide-[var(--pg-border-subtle)]">
          <div className="px-5 py-4">
            <div className="text-[11px] font-medium text-[var(--pg-text-muted)] mb-1">
              {t('monDetail.uptime24h')}
            </div>
            <div className="text-[30px] font-semibold tracking-tight tabular-nums text-[var(--pg-text)]">
              {stats.total_checks_24h > 0 ? `${stats.uptime_24h.toFixed(2)}%` : '—'}
            </div>
            <div className="text-[11px] text-[var(--pg-text-secondary)] mt-1 tabular-nums">
              {t('monDetail.checksOk', { ok: stats.ok_checks_24h, total: stats.total_checks_24h })}
            </div>
          </div>

          <div className="px-5 py-4">
            <div className="text-[11px] font-medium text-[var(--pg-text-muted)] mb-1">
              {t('monDetail.uptime7d30d')}
            </div>
            <div className="text-[30px] font-semibold tracking-tight tabular-nums text-[var(--pg-text)]">
              {stats.uptime_7d > 0 ? `${stats.uptime_7d.toFixed(2)}%` : '—'}
            </div>
            <div className="text-[11px] text-[var(--pg-text-secondary)] mt-1 tabular-nums">
              {t('monDetail.uptime30d', { val: stats.uptime_30d > 0 ? `${stats.uptime_30d.toFixed(2)}%` : '—' })}
            </div>
          </div>

          <div className="px-5 py-4">
            <div className="text-[11px] font-medium text-[var(--pg-text-muted)] mb-1">
              {t('monDetail.latency24h')}
            </div>
            <div className="text-[30px] font-semibold tracking-tight tabular-nums text-[var(--pg-text)]">
              {stats.avg_latency_ms > 0 ? `${Math.round(stats.avg_latency_ms)} ms` : '—'}
            </div>
            <div className="text-[11px] text-[var(--pg-text-secondary)] mt-1 tabular-nums">
              {t('monDetail.p95Last', {
                p95: stats.p95_latency_ms > 0 ? `${Math.round(stats.p95_latency_ms)} ms` : '—',
                last: m.last_check_at ? ` · ${m.last_latency_ms}ms` : '',
              })}
            </div>
          </div>

          <div className="px-5 py-4">
            <div className="flex items-center justify-between text-[11px] font-medium text-[var(--pg-text-muted)] mb-1">
              <span>{t('monDetail.tlsCert')}</span>
              {m.tls_expiry_at > 0 &&
                (m.tls_verified ? (
                  <ShieldCheck className="w-3.5 h-3.5 text-[var(--pg-ok)]" />
                ) : (
                  <ShieldAlert className="w-3.5 h-3.5 text-[var(--pg-warn)]" />
                ))}
            </div>
            {m.tls_expiry_at > 0 ? (
              <>
                <div
                  className={`text-[30px] font-semibold tracking-tight tabular-nums ${
                    m.tls_days_left <= 0
                      ? 'text-[var(--pg-danger)]'
                      : m.tls_days_left <= (m.config?.cert_warn_days || 14)
                        ? 'text-[var(--pg-warn)]'
                        : 'text-[var(--pg-ok)]'
                  }`}
                >
                  {m.tls_days_left <= 0
                    ? t('monDetail.expiredDays', { days: m.tls_days_left })
                    : t('monDetail.daysLeft', { days: m.tls_days_left })}
                </div>
                <div
                  className="text-[11px] text-[var(--pg-text-secondary)] mt-1 truncate"
                  title={`${m.tls_issuer} · ${m.tls_subject}`}
                >
                  {expiryDateStr} · {m.tls_verified ? t('monDetail.verified') : t('monDetail.skipVerify')}
                </div>
              </>
            ) : (
              <>
                <div className="text-[30px] font-semibold text-[var(--pg-text-muted)]">—</div>
                <div className="text-[11px] text-[var(--pg-text-secondary)] mt-1">
                  {m.type === 'tcp' ? t('monDetail.nonTls') : t('monDetail.noTls')}
                </div>
              </>
            )}
          </div>
        </div>
      </section>

      {m.tls_expiry_at > 0 && (
        <div className="pg-card rounded-2xl px-5 py-3 flex flex-wrap items-center gap-x-6 gap-y-1.5 text-xs">
          <div>
            <span className="text-[var(--pg-text-muted)]">{t('monDetail.subject')} </span>
            <span className="font-mono text-[var(--pg-text)]">{m.tls_subject || '—'}</span>
          </div>
          <div>
            <span className="text-[var(--pg-text-muted)]">{t('monDetail.issuer')} </span>
            <span className="font-mono text-[var(--pg-text)]">{m.tls_issuer || '—'}</span>
          </div>
          <div>
            <span className="text-[var(--pg-text-muted)]">{t('monDetail.expires')} </span>
            <span className="font-mono text-[var(--pg-text)]">{expiryDateStr}</span>
          </div>
          <div>
            <span className="text-[var(--pg-text-muted)]">{t('monDetail.chain')} </span>
            <span className={m.tls_verified ? 'text-[var(--pg-ok)] font-medium' : 'text-[var(--pg-warn)] font-medium'}>
              {m.tls_verified ? t('monDetail.trustedCa') : t('monDetail.selfSignedSkip')}
            </span>
          </div>
        </div>
      )}

      {/* 60-tick Heartbeat Strip */}
      <div className="pg-card rounded-2xl p-4 sm:px-5 space-y-2.5">
        <div className="flex items-center justify-between text-xs">
          <span className="font-semibold text-[var(--pg-text)]">{t('monDetail.recent60')}</span>
          <span className="text-[11px] text-[var(--pg-text-secondary)] tabular-nums">
            {t('monDetail.lastChecked', {
              time: m.last_check_at ? formatRelativeTime(m.last_check_at) : t('common.never'),
            })}
          </span>
        </div>
        <HeartbeatBar checks={recent_checks} slots={60} />
      </div>

      {/* Latency Trend Chart */}
      <div className="space-y-2.5">
        <div className="flex items-center justify-end">
          <div className="inline-flex items-center gap-0.5 rounded-[10px] border border-[var(--pg-border)] bg-[var(--pg-surface)] p-0.5">
            {RANGES.map((r) => (
              <button
                key={r}
                onClick={() => setRange(r)}
                className={`px-2.5 py-1 rounded-md text-xs font-mono transition-colors duration-150 ${
                  range === r
                    ? 'bg-[var(--pg-accent-soft)] text-[var(--pg-accent)] font-semibold'
                    : 'text-[var(--pg-text-muted)] hover:text-[var(--pg-text)]'
                }`}
              >
                {r}
              </button>
            ))}
          </div>
        </div>

        <ChartSyncProvider>
          <SyncChart
            title={t('monDetail.chartTitle')}
            subtitle={t('monDetail.chartSubtitle', { count: results.length, range })}
            series={latencySeries}
            height={190}
            minMax={10}
            formatValue={(v) => `${Math.round(v)} ms`}
            includeDate={range === '7d' || range === '30d'}
          />
        </ChartSyncProvider>
      </div>

      {/* Recent Check History Table */}
      <div className="pg-card rounded-2xl overflow-hidden">
        <div className="px-5 py-3 border-b border-[var(--pg-border-subtle)] flex items-center justify-between">
          <span className="text-[13px] font-semibold text-[var(--pg-text)]">{t('monDetail.history')}</span>
          <label className="flex items-center gap-2 text-xs text-[var(--pg-text-secondary)] cursor-pointer whitespace-nowrap">
            <input
              type="checkbox"
              checked={failuresOnly}
              onChange={(e) => setFailuresOnly(e.target.checked)}
              className="h-3.5 w-3.5 accent-[var(--pg-accent)]"
            />
            {t('monDetail.issuesOnly')}
          </label>
        </div>

        {tableRows.length === 0 ? (
          <div className="p-8 text-center text-xs text-[var(--pg-text-secondary)]">
            {failuresOnly ? t('monDetail.noIssues') : t('monDetail.noChecks')}
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-xs">
              <thead className="border-b border-[var(--pg-border-subtle)] text-[11px] text-[var(--pg-text-muted)] bg-[var(--pg-canvas)]/35">
                <tr>
                  <th className="px-5 py-2.5 font-medium whitespace-nowrap">{t('monDetail.col.time')}</th>
                  <th className="px-4 py-2.5 font-medium whitespace-nowrap">{t('monDetail.col.status')}</th>
                  <th className="px-4 py-2.5 font-medium whitespace-nowrap">{t('monDetail.col.code')}</th>
                  <th className="px-4 py-2.5 font-medium whitespace-nowrap">{t('monDetail.col.latency')}</th>
                  <th className="px-5 py-2.5 font-medium whitespace-nowrap">{t('monDetail.col.detail')}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--pg-border-subtle)]">
                {tableRows.map((row) => (
                  <tr
                    key={row.id}
                    className="hover:bg-[var(--pg-surface-hover)] transition-colors duration-150"
                  >
                    <td className="px-5 py-2.5 font-mono text-[var(--pg-text-secondary)] whitespace-nowrap tabular-nums">
                      {formatClock(row.ts, true)}
                    </td>
                    <td className="px-4 py-2.5 whitespace-nowrap">
                      <span
                        className={`inline-flex items-center gap-1.5 font-medium ${
                          !row.ok
                            ? 'text-[var(--pg-danger)]'
                            : row.status === 'degraded'
                              ? 'text-[var(--pg-warn)]'
                              : 'text-[var(--pg-ok)]'
                        }`}
                      >
                        <span
                          className={`w-1.5 h-1.5 rounded-full ${
                            !row.ok
                              ? 'bg-[var(--pg-danger-solid)]'
                              : row.status === 'degraded'
                                ? 'bg-[var(--pg-warn-solid)]'
                                : 'bg-[var(--pg-ok-solid)]'
                          }`}
                        />
                        {statusLabel(row.status)}
                      </span>
                    </td>
                    <td className="px-4 py-2.5 font-mono text-[var(--pg-text-secondary)] whitespace-nowrap tabular-nums">
                      {row.status_code ? row.status_code : '—'}
                    </td>
                    <td className="px-4 py-2.5 font-mono tabular-nums text-[var(--pg-text)] whitespace-nowrap">
                      {row.latency_ms} ms
                    </td>
                    <td className="px-5 py-2.5 font-mono text-[11px] text-[var(--pg-danger)] break-all">
                      {row.error ||
                        (row.status === 'degraded' && row.tls_expiry_at
                          ? t('monDetail.tlsWarnRow', { days: row.tls_days_left ?? 0 })
                          : '—')}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </div>

      {showEdit && (
        <MonitorFormModal
          existing={m}
          defaultProxyConfigured={detail.default_proxy_configured}
          defaultProxyDisplay={detail.default_proxy_display}
          onClose={() => setShowEdit(false)}
          onSaved={() => {
            loadDetail();
            onChanged();
          }}
        />
      )}
    </div>
  );
}
