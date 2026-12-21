import { useCallback, useEffect, useMemo, useState } from 'react';
import {
  ArrowLeft,
  BellOff,
  CheckCircle2,
  ExternalLink,
  MessageSquare,
  Send,
  ShieldAlert,
  XCircle,
} from 'lucide-react';
import { api, formatClock } from '../api/client';
import { QuickMuteMenu } from '../components/QuickMuteMenu';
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

  const snapshotEntries = useMemo(() => {
    if (!detail?.incident.snapshot_json) return [];
    try {
      const parsed = JSON.parse(detail.incident.snapshot_json) as Record<string, unknown>;
      return Object.entries(parsed).filter(([, v]) => v !== '' && v !== null && v !== undefined);
    } catch {
      return [];
    }
  }, [detail]);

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
        <button
          onClick={onBack}
          className="inline-flex items-center gap-1.5 text-xs text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] transition-colors duration-150"
        >
          <ArrowLeft className="w-3.5 h-3.5" /> {t('incDetail.back')}
        </button>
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

  const muteEntityType = inc.entity_type === 'container' ? 'host' : inc.entity_type;
  const muteEntityId = inc.entity_type === 'container' ? inc.entity_id.split(':')[0] : inc.entity_id;
  const matchingSilence = activeSilences.find(
    (s) =>
      (s.entity_type === '' && s.entity_id === '') ||
      (s.entity_type === inc.entity_type && (s.entity_id === '' || s.entity_id === inc.entity_id)) ||
      (inc.entity_type === 'container' && s.entity_type === 'host' && (s.entity_id === '' || s.entity_id === muteEntityId)),
  );

  const jumpToEntity = () => {
    if (inc.entity_type === 'host') {
      onSelectHost(inc.entity_id);
    } else if (inc.entity_type === 'container') {
      onSelectHost(muteEntityId);
    } else if (inc.entity_type === 'probe') {
      onSelectMonitor(inc.entity_id);
    }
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
      {/* Header */}
      <div className="flex flex-col sm:flex-row sm:items-start justify-between gap-3">
        <div className="space-y-1.5 min-w-0">
          <button
            onClick={onBack}
            className="inline-flex items-center gap-1 text-xs text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] transition-colors duration-150"
          >
            <ArrowLeft className="w-3.5 h-3.5" /> {t('incDetail.back')}
          </button>
          <div className="flex flex-wrap items-center gap-2">
            <h1 className="text-lg font-semibold tracking-tight text-[var(--pg-text)]">{localizedTitle}</h1>
            <span
              className={`px-2 py-0.5 rounded-md text-[11px] font-medium whitespace-nowrap ${
                inc.status === 'resolved'
                  ? 'bg-[var(--pg-surface-elevated)] text-[var(--pg-text-secondary)]'
                  : inc.severity === 'critical'
                    ? 'text-[var(--pg-danger)] bg-[var(--pg-danger-soft)]'
                    : 'text-[var(--pg-warn)] bg-[var(--pg-warn-soft)]'
              }`}
            >
              {severityLabel(inc.severity)}
            </span>
            <span
              className={`px-2 py-0.5 rounded-md text-[11px] font-medium whitespace-nowrap ${
                inc.status === 'resolved'
                  ? 'bg-[var(--pg-ok-soft)] text-[var(--pg-ok)]'
                  : inc.status === 'acknowledged'
                    ? 'text-[var(--pg-info)] bg-[var(--pg-info-soft)]'
                    : 'text-[var(--pg-danger)] bg-[var(--pg-danger-soft)]'
              }`}
            >
              {statusLabel(inc.status)}
            </span>
          </div>
          <p className="text-xs text-[var(--pg-text-secondary)]">{localizedSummary}</p>
          <div className="text-[11px] font-mono text-[var(--pg-text-secondary)] tabular-nums flex flex-wrap gap-x-3 gap-y-1">
            <span>{t('incDetail.ruleLabel', { name: localizedRule })}</span>
            <span>
              {t('incDetail.triggeredLabel', {
                clock: formatClock(inc.triggered_at, true),
                rel: formatRelativeTime(inc.triggered_at),
              })}
            </span>
            {inc.status === 'resolved' && inc.mttr_sec !== undefined && (
              <span className="text-[var(--pg-ok)] font-medium">
                {t('incDetail.resolvedAfter', {
                  dur: formatDurationSec(inc.mttr_sec),
                  reason: resolveReasonLabel(inc.resolve_reason),
                })}
              </span>
            )}
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2 shrink-0">
          <button
            onClick={jumpToEntity}
            className="px-3 py-1.5 rounded-lg border border-[var(--pg-border)] bg-[var(--pg-surface)] text-xs font-medium text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)] flex items-center gap-1.5 transition-colors duration-150 whitespace-nowrap"
          >
            {inc.entity_type === 'probe'
              ? t('incDetail.inspectMonitor')
              : isNet
                ? t('incDetail.inspectNetwork')
                : t('incDetail.inspectHost')}
            <ExternalLink className="w-3.5 h-3.5" />
          </button>

          <QuickMuteMenu
            entityType={muteEntityType}
            entityId={muteEntityId}
            entityName={inc.entity_name}
            activeSilence={matchingSilence}
            onChanged={onChanged}
          />

          {inc.status === 'open' && (
            <button
              disabled={busy}
              onClick={handleAck}
              className="px-3 py-1.5 rounded-lg border border-[var(--pg-info-border)] bg-[var(--pg-info-soft)] text-xs font-medium text-[var(--pg-info)] disabled:opacity-40 transition-colors duration-150 whitespace-nowrap"
            >
              {t('inc.acknowledge')}
            </button>
          )}
          {inc.status !== 'resolved' && (
            <button
              disabled={busy}
              onClick={handleResolve}
              className="pg-btn-primary px-3 py-1.5 rounded-lg text-xs font-semibold disabled:opacity-40 whitespace-nowrap"
            >
              {t('inc.resolve')}
            </button>
          )}
        </div>
      </div>

      {/* Frozen Fault Snapshot Card */}
      {snapshotEntries.length > 0 && (
        <div className="pg-card rounded-2xl p-4 space-y-2.5">
          <div className="text-[13px] font-semibold text-[var(--pg-text)]">{t('incDetail.snapshot')}</div>
          <div className="grid grid-cols-2 sm:grid-cols-3 lg:grid-cols-4 gap-2.5">
            {snapshotEntries.map(([k, v]) => (
              <div
                key={k}
                className="rounded-lg border border-[var(--pg-border)] bg-[var(--pg-surface-elevated)]/60 px-3 py-2"
              >
                <div className="text-[11px] font-mono uppercase text-[var(--pg-text-muted)]">{k}</div>
                <div className="text-xs font-mono text-[var(--pg-text)] mt-0.5 break-all">
                  {typeof v === 'object' ? JSON.stringify(v) : String(v)}
                </div>
              </div>
            ))}
          </div>
        </div>
      )}

      {/* Incident Timeline */}
      <div className="pg-card rounded-2xl p-4 space-y-4">
        <div className="text-[13px] font-semibold text-[var(--pg-text)]">{t('incDetail.timeline')}</div>

        <div className="space-y-3">
          {events.map((ev) => (
            <div key={ev.id} className="flex items-start gap-3">
              <div className="w-7 h-7 rounded-lg bg-[var(--pg-surface-elevated)] border border-[var(--pg-border)] flex items-center justify-center shrink-0 mt-0.5">
                {eventIcon(ev.type)}
              </div>
              <div className="min-w-0 flex-1 border-b border-[var(--pg-border)]/60 pb-3 last:border-b-0">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="flex items-center gap-2 text-xs">
                    <span className="font-semibold">{eventTypeLabel(ev.type)}</span>
                    {ev.actor && (
                      <span className="text-[11px] font-mono text-[var(--pg-text-secondary)]">
                        {t('incDetail.byActor', { actor: ev.actor })}
                      </span>
                    )}
                  </div>
                  <span className="text-[11px] font-mono text-[var(--pg-text-secondary)]">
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

        <form onSubmit={handleAddNote} className="flex items-center gap-2 pt-2 border-t border-[var(--pg-border)]">
          <input
            type="text"
            placeholder={t('incDetail.notePlaceholder')}
            value={note}
            onChange={(e) => setNote(e.target.value)}
            className="pg-input flex-1 rounded-lg px-3 py-2 text-xs"
          />
          <button
            type="submit"
            disabled={postingNote || !note.trim()}
            className="px-3.5 py-2 rounded-lg border border-[var(--pg-border-strong)] text-xs font-medium text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)] disabled:opacity-40 whitespace-nowrap"
          >
            {postingNote ? t('incDetail.adding') : t('incDetail.addNote')}
          </button>
        </form>
      </div>
    </div>
  );
}
