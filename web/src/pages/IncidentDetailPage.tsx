import React, { useCallback, useEffect, useMemo, useState } from 'react';
import {
  BellOff,
  Check,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  ExternalLink,
  MessageSquare,
  Send,
  ShieldAlert,
  XCircle,
} from 'lucide-react';
import { api, formatClock } from '../api/client';
import { QuickMuteMenu } from '../components/QuickMuteMenu';
import { Button, PageHeader } from '../components/ui';
import { useI18n } from '../i18n';
import { localizeIncidentText, localizeRuleNameString } from '../i18n/incidentText';
import type { IncidentDetailResponse, Silence } from '../types/monitor';

interface IncidentDetailPageProps {
  incidentId: string;
  liveTick: number;
  activeSilences: Silence[];
  networkDeviceIds: Set<string>;
  onBack: () => void;
  onSelectHost: (id: string) => void;
  onSelectMonitor: (id: string) => void;
  onChanged: () => void;
}

interface SnapshotGroup {
  id: string;
  label: string;
  items: { label: string; value: string }[];
}

function asNum(v: unknown): number | null {
  if (typeof v === 'number' && Number.isFinite(v)) return v;
  if (typeof v === 'string' && v.trim() !== '' && Number.isFinite(Number(v))) return Number(v);
  return null;
}

function asStr(v: unknown): string {
  if (v === null || v === undefined) return '';
  if (Array.isArray(v)) return v.map((x) => String(x)).join(', ');
  if (typeof v === 'object') return JSON.stringify(v);
  return String(v);
}

export function IncidentDetailPage({
  incidentId,
  liveTick,
  activeSilences,
  networkDeviceIds,
  onBack,
  onSelectHost,
  onSelectMonitor,
  onChanged,
}: IncidentDetailPageProps) {
  const {
    locale,
    t,
    formatRelativeTime,
    formatDurationSec,
    formatUptime,
    statusLabel,
    severityLabel,
    eventTypeLabel,
    resolveReasonLabel,
  } = useI18n();
  const [detail, setDetail] = useState<IncidentDetailResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState('');
  const [postingNote, setPostingNote] = useState(false);
  const [showRawSnapshot, setShowRawSnapshot] = useState(false);

  const load = useCallback(async () => {
    try {
      const res = await api.getIncident(incidentId);
      setDetail(res);
      setError('');
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to load incident');
    } finally {
      setLoading(false);
    }
  }, [incidentId]);

  useEffect(() => {
    load();
  }, [load, liveTick]);

  const { snapshotGroups, rawSnapshotEntries } = useMemo(() => {
    if (!detail?.incident.snapshot_json) {
      return { snapshotGroups: [] as SnapshotGroup[], rawSnapshotEntries: [] as [string, unknown][] };
    }
    let parsed: Record<string, unknown> = {};
    try {
      parsed = JSON.parse(detail.incident.snapshot_json) as Record<string, unknown>;
    } catch {
      return { snapshotGroups: [], rawSnapshotEntries: [] };
    }

    const rawEntries = Object.entries(parsed).filter(([, v]) => v !== '' && v !== null && v !== undefined);
    const isZh = locale === 'zh-CN';
    const groups: SnapshotGroup[] = [];

    // 1. Resources (CPU, Mem, Disk, SoftIRQ, Conntrack)
    const resourceItems: { label: string; value: string }[] = [];
    const cpu = asNum(parsed.cpu_pct);
    const mem = asNum(parsed.mem_pct);
    const disk = asNum(parsed.disk_pct);
    const si0 = asNum(parsed.cpu0_softirq_pct);
    const si1 = asNum(parsed.cpu1_softirq_pct);
    const ctEntries = asNum(parsed.conntrack_entries);
    const ctLimit = asNum(parsed.conntrack_limit);
    if (cpu !== null) resourceItems.push({ label: 'CPU', value: `${cpu.toFixed(1)}%` });
    if (mem !== null) resourceItems.push({ label: isZh ? '内存' : 'Memory', value: `${mem.toFixed(1)}%` });
    if (disk !== null && disk > 0) resourceItems.push({ label: isZh ? '磁盘' : 'Disk', value: `${disk.toFixed(1)}%` });
    if (si0 !== null || si1 !== null) {
      resourceItems.push({
        label: 'SoftIRQ',
        value: `CPU0 ${(si0 ?? 0).toFixed(1)}% · CPU1 ${(si1 ?? 0).toFixed(1)}%`,
      });
    }
    if (ctEntries !== null) {
      resourceItems.push({
        label: 'Conntrack',
        value: ctLimit ? `${ctEntries.toLocaleString()} / ${ctLimit.toLocaleString()}` : ctEntries.toLocaleString(),
      });
    }
    if (resourceItems.length > 0) {
      groups.push({ id: 'resource', label: t('incDetail.snapGroup.resource'), items: resourceItems });
    }

    // 2. Load average (ordered 1m / 5m / 15m)
    const l1 = asNum(parsed.load1);
    const l5 = asNum(parsed.load5);
    const l15 = asNum(parsed.load15);
    if (l1 !== null || l5 !== null || l15 !== null) {
      groups.push({
        id: 'load',
        label: t('incDetail.snapGroup.load'),
        items: [
          {
            label: '1m / 5m / 15m',
            value: `${l1 !== null ? l1.toFixed(2) : '—'} / ${l5 !== null ? l5.toFixed(2) : '—'} / ${l15 !== null ? l15.toFixed(2) : '—'}`,
          },
        ],
      });
    }

    // 3. Host & Network metadata
    const hostItems: { label: string; value: string }[] = [];
    const hostname = asStr(parsed.hostname);
    const ips = asStr(parsed.ip_addrs);
    const uptime = asNum(parsed.uptime_sec);
    const lastSeen = asNum(parsed.last_seen_at);
    const statusStr = asStr(parsed.status);
    if (ips) hostItems.push({ label: 'IP', value: ips });
    if (hostname) hostItems.push({ label: isZh ? '主机名' : 'Hostname', value: hostname });
    if (uptime !== null && uptime > 0) hostItems.push({ label: isZh ? '运行时长' : 'Uptime', value: formatUptime(uptime) });
    if (lastSeen !== null && lastSeen > 0) {
      hostItems.push({ label: isZh ? '最后心跳' : 'Last seen', value: formatClock(lastSeen, true) });
    }
    if (statusStr) hostItems.push({ label: isZh ? '状态' : 'Status', value: statusLabel(statusStr) });
    if (hostItems.length > 0) {
      groups.push({ id: 'network', label: t('incDetail.snapGroup.network'), items: hostItems });
    }

    // 4. Probe & TLS
    const probeItems: { label: string; value: string }[] = [];
    const target = asStr(parsed.target);
    const statusCode = asNum(parsed.status_code);
    const latencyMs = asNum(parsed.latency_ms);
    const tlsDays = asNum(parsed.tls_days_left);
    const probeErr = asStr(parsed.error || parsed.last_error);
    if (target) probeItems.push({ label: isZh ? '拨测地址' : 'Target', value: target });
    if (statusCode !== null && statusCode > 0) probeItems.push({ label: isZh ? '状态码' : 'HTTP', value: String(statusCode) });
    if (latencyMs !== null && latencyMs > 0) probeItems.push({ label: isZh ? '延迟' : 'Latency', value: `${Math.round(latencyMs)} ms` });
    if (tlsDays !== null) probeItems.push({ label: isZh ? '证书剩余' : 'TLS left', value: isZh ? `${tlsDays} 天` : `${tlsDays}d` });
    if (probeErr) probeItems.push({ label: isZh ? '错误信息' : 'Error', value: probeErr });
    if (probeItems.length > 0) {
      groups.push({ id: 'probe', label: t('incDetail.snapGroup.probe'), items: probeItems });
    }

    // 5. Evaluation (Observed vs Threshold)
    const evalItems: { label: string; value: string }[] = [];
    const metric = asStr(parsed.metric);
    const observed = asNum(parsed.observed_value);
    const threshold = asNum(parsed.threshold);
    if (metric) evalItems.push({ label: isZh ? '触发指标' : 'Metric', value: metric });
    if (observed !== null && threshold !== null) {
      const unit = metric === 'offline' ? (isZh ? '秒' : 's') : metric.includes('pct') || metric === 'cpu' || metric === 'mem' || metric === 'disk' ? '%' : '';
      evalItems.push({
        label: isZh ? '实测 / 阈值' : 'Observed / Threshold',
        value: `${observed}${unit} ≥ ${threshold}${unit}`,
      });
    }
    if (evalItems.length > 0) {
      groups.push({ id: 'trigger', label: t('incDetail.snapGroup.trigger'), items: evalItems });
    }

    return { snapshotGroups: groups, rawSnapshotEntries: rawEntries };
  }, [detail, locale, t, formatUptime, statusLabel]);

  const handleAck = async () => {
    setBusy(true);
    try {
      await api.ackIncident(incidentId);
      await load();
      onChanged();
    } finally {
      setBusy(false);
    }
  };

  const handleResolve = async () => {
    setBusy(true);
    try {
      await api.resolveIncident(incidentId);
      await load();
      onChanged();
    } finally {
      setBusy(false);
    }
  };

  const handleAddNote = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!note.trim()) return;
    setPostingNote(true);
    try {
      await api.addIncidentComment(incidentId, note.trim());
      setNote('');
      await load();
    } finally {
      setPostingNote(false);
    }
  };

  if (loading) {
    return (
      <div className="pg-card rounded-2xl p-10 text-center text-xs text-[var(--pg-text-secondary)]">
        {t('incDetail.loading')}
      </div>
    );
  }

  if (error || !detail) {
    return (
      <div className="max-w-[1360px] mx-auto space-y-4">
        <PageHeader compact onBack={onBack} backLabel={t('incDetail.back')} title={t('nav.incidents')} />
        <div className="pg-card rounded-2xl p-8 text-center text-xs text-[var(--pg-danger)]">
          {error || t('incDetail.notFound')}
        </div>
      </div>
    );
  }

  const { incident: inc, events } = detail;
  const isNet = inc.entity_type === 'host' && networkDeviceIds.has(inc.entity_id);
  const { title: localizedTitle, summary: localizedSummary } = localizeIncidentText(inc, locale, isNet);
  const localizedRule = inc.rule_name ? localizeRuleNameString(inc.rule_name, locale) : '—';
  const notifSentCount = events.filter((e) => e.type === 'notified').length;

  const muteEntityType = inc.entity_type === 'container' ? 'host' : inc.entity_type;
  const muteEntityId = inc.entity_type === 'container' ? inc.entity_id.split(':')[0] : inc.entity_id;
  const matchingSilence = activeSilences.find(
    (s) =>
      (s.entity_type === '' && s.entity_id === '') ||
      (s.entity_type === inc.entity_type && (s.entity_id === '' || s.entity_id === inc.entity_id)) ||
      (inc.entity_type === 'container' &&
        s.entity_type === 'host' &&
        (s.entity_id === '' || s.entity_id === muteEntityId)),
  );

  const jumpToEntity = () => {
    if (inc.entity_type === 'host') onSelectHost(inc.entity_id);
    else if (inc.entity_type === 'container') onSelectHost(muteEntityId);
    else if (inc.entity_type === 'probe') onSelectMonitor(inc.entity_id);
  };

  const eventIcon = (type: string) => {
    switch (type) {
      case 'triggered':
        return <ShieldAlert className="w-3.5 h-3.5 text-[var(--pg-danger)]" />;
      case 'notified':
        return <Send className="w-3.5 h-3.5 text-[var(--pg-info)]" />;
      case 'notify_failed':
        return <XCircle className="w-3.5 h-3.5 text-[var(--pg-danger)]" />;
      case 'silenced':
        return <BellOff className="w-3.5 h-3.5 text-[var(--pg-warn)]" />;
      case 'acknowledged':
        return <CheckCircle2 className="w-3.5 h-3.5 text-[var(--pg-info)]" />;
      case 'resolved':
        return <CheckCircle2 className="w-3.5 h-3.5 text-[var(--pg-ok)]" />;
      default:
        return <MessageSquare className="w-3.5 h-3.5 text-[var(--pg-text-secondary)]" />;
    }
  };

  return (
    <div className="max-w-[1360px] mx-auto space-y-5">
      {/* Unified Detail PageHeader */}
      <PageHeader
        compact
        onBack={onBack}
        backLabel={t('incDetail.back')}
        title={localizedTitle}
        badges={
          <>
            <span
              className={`px-2 py-0.5 rounded-full text-[11px] font-medium whitespace-nowrap ${
                inc.status === 'resolved'
                  ? 'bg-[var(--pg-surface-elevated)] text-[var(--pg-text-secondary)]'
                  : inc.severity === 'critical'
                    ? 'text-[var(--pg-danger)] bg-[var(--pg-danger-soft)] border border-[var(--pg-danger-border)]'
                    : 'text-[var(--pg-warn)] bg-[var(--pg-warn-soft)] border border-[var(--pg-warn-border)]'
              }`}
            >
              {severityLabel(inc.severity)}
            </span>
            <span
              className={`px-2 py-0.5 rounded-full text-[11px] font-medium whitespace-nowrap ${
                inc.status === 'resolved'
                  ? 'bg-[var(--pg-ok-soft)] text-[var(--pg-ok)] border border-[var(--pg-ok-border)]'
                  : inc.status === 'acknowledged'
                    ? 'text-[var(--pg-info)] bg-[var(--pg-info-soft)] border border-[var(--pg-info-border)]'
                    : 'text-[var(--pg-danger)] bg-[var(--pg-danger-soft)] border border-[var(--pg-danger-border)]'
              }`}
            >
              {statusLabel(inc.status)}
            </span>
          </>
        }
        subtitle={localizedSummary}
      />

      {/* Two-Column Layout: Main (Snapshot + Timeline) + Right Metadata & Actions Sidebar */}
      <div className="grid grid-cols-1 lg:grid-cols-12 gap-5 items-start">
        {/* Main Column (8 cols) */}
        <div className="lg:col-span-8 space-y-5 min-w-0">
          {/* Humanized Fault Snapshot Card */}
          {rawSnapshotEntries.length > 0 && (
            <section className="pg-card rounded-2xl overflow-hidden">
              <div className="px-5 py-3.5 border-b border-[var(--pg-border-subtle)] flex items-center justify-between gap-2">
                <h2 className="text-[13px] font-semibold text-[var(--pg-text)]">{t('incDetail.snapshot')}</h2>
                <button
                  type="button"
                  onClick={() => setShowRawSnapshot((v) => !v)}
                  className="inline-flex items-center gap-1 text-[11.5px] text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] transition-colors"
                >
                  {showRawSnapshot ? <ChevronDown className="w-3.5 h-3.5" /> : <ChevronRight className="w-3.5 h-3.5" />}
                  {t('incDetail.snapRawToggle', { n: rawSnapshotEntries.length })}
                </button>
              </div>

              {snapshotGroups.length > 0 && (
                <div className="divide-y divide-[var(--pg-border-subtle)]">
                  {snapshotGroups.map((grp) => (
                    <div key={grp.id} className="px-5 py-3 grid grid-cols-1 sm:grid-cols-[120px_minmax(0,1fr)] gap-2 items-baseline">
                      <div className="text-xs font-medium text-[var(--pg-text-muted)]">{grp.label}</div>
                      <div className="flex flex-wrap gap-x-5 gap-y-1.5 text-xs">
                        {grp.items.map((it) => (
                          <div key={it.label} className="inline-flex items-baseline gap-1.5 min-w-0">
                            <span className="text-[var(--pg-text-muted)]">{it.label}</span>
                            <span className="font-mono font-medium text-[var(--pg-text)] tabular-nums break-all">
                              {it.value}
                            </span>
                          </div>
                        ))}
                      </div>
                    </div>
                  ))}
                </div>
              )}

              {showRawSnapshot && (
                <div className="px-5 py-3.5 border-t border-[var(--pg-border-subtle)] bg-[var(--pg-canvas)]/40 grid grid-cols-2 sm:grid-cols-3 gap-2">
                  {rawSnapshotEntries.map(([k, v]) => (
                    <div
                      key={k}
                      className="rounded-[6px] border border-[var(--pg-border-subtle)] bg-[var(--pg-surface)] px-2.5 py-1.5"
                    >
                      <div className="text-[10px] font-mono uppercase text-[var(--pg-text-muted)] truncate">{k}</div>
                      <div className="text-[11.5px] font-mono text-[var(--pg-text-secondary)] mt-0.5 break-all">
                        {typeof v === 'object' ? JSON.stringify(v) : String(v)}
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </section>
          )}

          {/* Incident Timeline + Note Form */}
          <section className="pg-card rounded-2xl p-5 space-y-4">
            <h2 className="text-[13px] font-semibold text-[var(--pg-text)]">{t('incDetail.timeline')}</h2>

            <div className="space-y-3">
              {events.map((ev) => (
                <div key={ev.id} className="flex items-start gap-3">
                  <div className="w-7 h-7 rounded-[6px] bg-[var(--pg-surface-elevated)] border border-[var(--pg-border-subtle)] flex items-center justify-center shrink-0 mt-0.5">
                    {eventIcon(ev.type)}
                  </div>
                  <div className="min-w-0 flex-1 border-b border-[var(--pg-border-subtle)] pb-3 last:border-b-0">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <div className="flex items-center gap-2 text-xs">
                        <span className="font-semibold text-[var(--pg-text)]">{eventTypeLabel(ev.type)}</span>
                        {ev.actor && (
                          <span className="text-[11px] font-mono text-[var(--pg-text-muted)]">
                            {t('incDetail.byActor', { actor: ev.actor })}
                          </span>
                        )}
                      </div>
                      <span className="text-[11px] font-mono text-[var(--pg-text-muted)] tabular-nums">
                        {formatClock(ev.ts, true)}
                      </span>
                    </div>
                    {ev.message && (
                      <p className="text-xs text-[var(--pg-text-secondary)] mt-1 break-words">{ev.message}</p>
                    )}
                  </div>
                </div>
              ))}
            </div>

            <form onSubmit={handleAddNote} className="flex items-center gap-2 pt-3 border-t border-[var(--pg-border-subtle)]">
              <input
                type="text"
                placeholder={t('incDetail.notePlaceholder')}
                value={note}
                onChange={(e) => setNote(e.target.value)}
                className="pg-input flex-1 h-8 rounded-[6px] px-3 text-xs"
              />
              <Button
                type="submit"
                variant="secondary"
                size="md"
                loading={postingNote}
                disabled={!note.trim()}
              >
                {t('incDetail.addNote')}
              </Button>
            </form>
          </section>
        </div>

        {/* Sticky Right Meta & Actions Sidebar (4 cols) */}
        <aside className="lg:col-span-4 pg-card rounded-2xl p-5 space-y-4 lg:sticky lg:top-20">
          <div className="flex items-center justify-between gap-2">
            <h2 className="text-[13px] font-semibold text-[var(--pg-text)]">{t('incDetail.metaCard')}</h2>
          </div>

          {/* Uniform 32px Actions */}
          <div className="flex flex-wrap items-center gap-2">
            {inc.status !== 'resolved' && (
              <Button
                variant="primary"
                size="md"
                loading={busy}
                icon={<Check className="w-3.5 h-3.5" />}
                onClick={handleResolve}
              >
                {t('inc.resolve')}
              </Button>
            )}
            {inc.status === 'open' && (
              <Button variant="secondary" size="md" disabled={busy} onClick={handleAck}>
                {t('inc.acknowledge')}
              </Button>
            )}
            <QuickMuteMenu
              entityType={muteEntityType}
              entityId={muteEntityId}
              entityName={inc.entity_name}
              activeSilence={matchingSilence}
              onChanged={onChanged}
            />
          </div>

          <dl className="divide-y divide-[var(--pg-border-subtle)] text-xs border-t border-[var(--pg-border-subtle)]">
            <div className="py-2.5 flex items-center justify-between gap-3">
              <dt className="text-[var(--pg-text-muted)] shrink-0">{t('incDetail.target')}</dt>
              <dd className="min-w-0">
                <button
                  type="button"
                  onClick={jumpToEntity}
                  className="inline-flex items-center gap-1 font-medium text-[var(--pg-accent)] hover:underline truncate max-w-full"
                >
                  <span className="truncate">{inc.entity_name}</span>
                  <ExternalLink className="w-3 h-3 shrink-0" />
                </button>
              </dd>
            </div>
            <div className="py-2.5 flex items-center justify-between gap-3">
              <dt className="text-[var(--pg-text-muted)] shrink-0">{t('incDetail.rule')}</dt>
              <dd className="text-[var(--pg-text)] font-medium text-right truncate">{localizedRule}</dd>
            </div>
            <div className="py-2.5 flex items-center justify-between gap-3">
              <dt className="text-[var(--pg-text-muted)] shrink-0">{t('incDetail.triggered')}</dt>
              <dd className="text-[var(--pg-text)] font-mono tabular-nums text-right">
                {formatClock(inc.triggered_at, true)}
                <span className="block text-[11px] font-sans text-[var(--pg-text-muted)]">
                  {formatRelativeTime(inc.triggered_at)}
                </span>
              </dd>
            </div>
            <div className="py-2.5 flex items-center justify-between gap-3">
              <dt className="text-[var(--pg-text-muted)] shrink-0">{t('incDetail.resolution')}</dt>
              <dd className="text-right tabular-nums">
                {inc.status === 'resolved' && inc.mttr_sec !== undefined ? (
                  <span className="text-[var(--pg-ok)] font-medium">
                    {resolveReasonLabel(inc.resolve_reason)} · {formatDurationSec(inc.mttr_sec)}
                  </span>
                ) : (
                  <span className="text-[var(--pg-warn)] font-medium">{statusLabel(inc.status)}</span>
                )}
              </dd>
            </div>
            <div className="py-2.5 flex items-center justify-between gap-3">
              <dt className="text-[var(--pg-text-muted)] shrink-0">{t('incDetail.notifications')}</dt>
              <dd className="text-[var(--pg-text-secondary)] tabular-nums">
                {notifSentCount > 0 ? t('incDetail.notifCount', { n: notifSentCount }) : t('incDetail.notifNone')}
              </dd>
            </div>
          </dl>
        </aside>
      </div>
    </div>
  );
}
