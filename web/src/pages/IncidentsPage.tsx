import { useCallback, useEffect, useState } from 'react';
import {
  AlertTriangle,
  Bell,
  BellOff,
  Check,
  CheckCircle2,
  Edit3,
  ExternalLink,
  Plus,
  Send,
  ShieldAlert,
  Trash2,
  XCircle,
} from 'lucide-react';
import { api, formatClock } from '../api/client';
import { ChannelFormModal } from '../components/ChannelFormModal';
import { RuleFormModal } from '../components/RuleFormModal';
import { useI18n } from '../i18n';
import { localizeIncidentText, localizeRuleName } from '../i18n/incidentText';
import type {
  AlertRule,
  Incident,
  IncidentSummary,
  NotificationChannel,
  Silence,
} from '../types/monitor';

type SubTab = 'incidents' | 'rules' | 'channels' | 'silences';

interface IncidentsPageProps {
  liveTick: number;
  onSelectIncident: (id: string) => void;
  onSelectHost: (id: string) => void;
  onSelectMonitor: (id: string) => void;
  onChanged: () => void;
}

const EMPTY_SUMMARY: IncidentSummary = {
  open: 0,
  acknowledged: 0,
  active_total: 0,
  critical: 0,
  warning: 0,
  triggered_24h: 0,
  avg_mttr_24h_sec: 0,
};

export function IncidentsPage({
  liveTick,
  onSelectIncident,
  onSelectHost,
  onSelectMonitor,
  onChanged,
}: IncidentsPageProps) {
  const {
    locale,
    t,
    formatRelativeTime,
    formatDurationSec,
    statusLabel,
    severityLabel,
    entityTypeLabel,
    ruleTypeLabel,
    resolveReasonLabel,
  } = useI18n();
  const [subTab, setSubTab] = useState<SubTab>('incidents');

  const [summary, setSummary] = useState<IncidentSummary>(EMPTY_SUMMARY);
  const [incidents, setIncidents] = useState<Incident[]>([]);
  const [statusFilter, setStatusFilter] = useState<'all' | 'active' | 'open' | 'acknowledged' | 'resolved'>('all');
  const [severityFilter, setSeverityFilter] = useState<'all' | 'critical' | 'warning'>('all');
  const [loadingIncidents, setLoadingIncidents] = useState(true);
  const [busyId, setBusyId] = useState<string | null>(null);

  const [rules, setRules] = useState<AlertRule[]>([]);
  const [editingRule, setEditingRule] = useState<AlertRule | null | undefined>(undefined);

  const [channels, setChannels] = useState<NotificationChannel[]>([]);
  const [defaultProxyConfigured, setDefaultProxyConfigured] = useState(false);
  const [defaultProxyDisplay, setDefaultProxyDisplay] = useState('');
  const [editingChannel, setEditingChannel] = useState<NotificationChannel | null | undefined>(undefined);
  const [testFeedback, setTestFeedback] = useState<Record<string, { ok: boolean; msg: string }>>({});

  const [silences, setSilences] = useState<Silence[]>([]);
  const [newSilName, setNewSilName] = useState('');
  const [newSilDuration, setNewSilDuration] = useState(60);
  const [newSilComment, setNewSilComment] = useState('');
  const [creatingSil, setCreatingSil] = useState(false);

  const loadIncidents = useCallback(async () => {
    try {
      const res = await api.listIncidents({
        status: statusFilter === 'all' ? undefined : statusFilter,
        severity: severityFilter === 'all' ? undefined : severityFilter,
        limit: 100,
      });
      setSummary(res.summary);
      setIncidents(res.incidents ?? []);
    } finally {
      setLoadingIncidents(false);
    }
  }, [statusFilter, severityFilter]);

  const loadRules = useCallback(async () => {
    const res = await api.listAlertRules();
    setRules(res.rules ?? []);
  }, []);

  const loadChannels = useCallback(async () => {
    const res = await api.listAlertChannels();
    setChannels(res.channels ?? []);
    setDefaultProxyConfigured(Boolean(res.default_proxy_configured));
    setDefaultProxyDisplay(res.default_proxy_display || '');
  }, []);

  const loadSilences = useCallback(async () => {
    const res = await api.listSilences(false);
    setSilences(res.silences ?? []);
  }, []);

  useEffect(() => {
    loadIncidents();
  }, [loadIncidents, liveTick]);

  useEffect(() => {
    if (subTab === 'rules') {
      loadRules();
      loadChannels();
    } else if (subTab === 'channels') {
      loadChannels();
    } else if (subTab === 'silences') {
      loadSilences();
    }
  }, [subTab, loadRules, loadChannels, loadSilences]);

  const handleAck = async (e: React.MouseEvent, id: string) => {
    e.stopPropagation();
    setBusyId(id);
    try {
      await api.ackIncident(id);
      await loadIncidents();
      onChanged();
    } finally {
      setBusyId(null);
    }
  };

  const handleResolve = async (e: React.MouseEvent, id: string) => {
    e.stopPropagation();
    setBusyId(id);
    try {
      await api.resolveIncident(id);
      await loadIncidents();
      onChanged();
    } finally {
      setBusyId(null);
    }
  };

  const handleToggleRule = async (r: AlertRule) => {
    await api.updateAlertRule(r.id, { enabled: !r.enabled });
    await loadRules();
  };

  const handleDeleteRule = async (id: string) => {
    await api.deleteAlertRule(id);
    await loadRules();
  };

  const handleToggleChannel = async (ch: NotificationChannel) => {
    await api.updateAlertChannel(ch.id, { enabled: !ch.enabled });
    await loadChannels();
  };

  const handleDeleteChannel = async (id: string) => {
    await api.deleteAlertChannel(id);
    await loadChannels();
  };

  const handleTestChannel = async (id: string) => {
    setBusyId(id);
    try {
      const res = await api.testAlertChannel(id);
      setTestFeedback((prev) => ({
        ...prev,
        [id]: { ok: res.ok, msg: res.ok ? t('inc.testSent') : res.error || t('inc.testFailed') },
      }));
      await loadChannels();
    } catch (err) {
      setTestFeedback((prev) => ({
        ...prev,
        [id]: { ok: false, msg: err instanceof Error ? err.message : t('inc.testFailed') },
      }));
    } finally {
      setBusyId(null);
    }
  };

  const handleCreateGlobalSilence = async (e: React.FormEvent) => {
    e.preventDefault();
    setCreatingSil(true);
    try {
      await api.createSilence({
        name: newSilName.trim() || t('inc.newGlobalSilence'),
        duration_minutes: newSilDuration,
        comment: newSilComment.trim(),
      });
      setNewSilName('');
      setNewSilComment('');
      await loadSilences();
      onChanged();
    } finally {
      setCreatingSil(false);
    }
  };

  const handleDeleteSilence = async (id: string) => {
    await api.deleteSilence(id);
    await loadSilences();
    onChanged();
  };

  const jumpToEntity = (e: React.MouseEvent, inc: Incident) => {
    e.stopPropagation();
    if (inc.entity_type === 'host') {
      onSelectHost(inc.entity_id);
    } else if (inc.entity_type === 'container') {
      const hostId = inc.entity_id.split(':')[0];
      if (hostId) onSelectHost(hostId);
    } else if (inc.entity_type === 'probe') {
      onSelectMonitor(inc.entity_id);
    }
  };

  const channelTypeLabel = (ct: string) => {
    switch (ct) {
      case 'dingtalk':
        return t('chForm.type.dingtalk');
      case 'wecom':
        return t('chForm.type.wecom');
      case 'feishu':
        return t('chForm.type.feishu');
      case 'telegram':
        return t('chForm.type.telegram');
      default:
        return t('chForm.type.webhook');
    }
  };

  const ruleTypeShortCode = (rt: string): string => {
    const isZh = locale === 'zh-CN';
    switch (rt) {
      case 'host_offline':
        return isZh ? 'P1 · 离线' : 'P1 · Offline';
      case 'host_cpu':
        return 'P1 · CPU';
      case 'host_mem':
        return isZh ? 'P1 · 内存' : 'P1 · Mem';
      case 'host_disk':
        return isZh ? 'P1 · 磁盘' : 'P1 · Disk';
      case 'container_abnormal':
        return isZh ? 'P1 · 容器' : 'P1 · Docker';
      case 'probe_down':
        return isZh ? 'P2 · 连通' : 'P2 · Uptime';
      case 'probe_ssl':
        return 'P2 · TLS';
      case 'router_conntrack':
        return isZh ? '路由 · Conntrack' : 'Router · CT';
      case 'router_softirq':
        return isZh ? '路由 · SoftIRQ' : 'Router · SI';
      case 'router_guard':
        return isZh ? '路由 · 防封' : 'Router · Guard';
      default:
        return ruleTypeLabel(rt);
    }
  };

  const nowUnix = Math.floor(Date.now() / 1000);
  const hasCritical = summary.critical > 0;
  const hasActive = summary.active_total > 0;

  return (
    <div className="max-w-[1380px] mx-auto space-y-5">
      {/* Flush Underline Sub-Tabs */}
      <div className="flex flex-wrap items-end justify-between gap-3 border-b border-[var(--pg-border)]">
        <div className="flex items-center gap-6 overflow-x-auto -mb-px">
          {(
            [
              ['incidents', t('inc.tab.incidents'), summary.active_total > 0 ? String(summary.active_total) : undefined],
              ['rules', t('inc.tab.rules'), undefined],
              ['channels', t('inc.tab.channels'), undefined],
              ['silences', t('inc.tab.silences'), undefined],
            ] as const
          ).map(([id, label, badge]) => {
            const active = subTab === id;
            return (
              <button
                key={id}
                onClick={() => setSubTab(id)}
                className={`relative pb-3 pt-1 text-[13.5px] flex items-center gap-2 transition-colors duration-150 whitespace-nowrap border-b-2 ${
                  active
                    ? 'border-[var(--pg-accent)] text-[var(--pg-text)] font-medium'
                    : 'border-transparent text-[var(--pg-text-muted)] hover:text-[var(--pg-text-secondary)] font-normal'
                }`}
              >
                {label}
                {badge && (
                  <span
                    className={`px-1.5 py-0.5 rounded-full text-[11px] font-mono font-semibold tabular-nums leading-none ${
                      hasCritical
                        ? 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)]'
                        : 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)]'
                    }`}
                  >
                    {badge}
                  </span>
                )}
              </button>
            );
          })}
        </div>

        <div className="flex items-center gap-2 pb-2">
          {subTab === 'rules' && (
            <button
              onClick={() => setEditingRule(null)}
              className="pg-btn-primary px-3 py-1.5 rounded-lg text-xs font-semibold flex items-center gap-1.5 whitespace-nowrap"
            >
              <Plus className="w-3.5 h-3.5" /> {t('inc.addRule')}
            </button>
          )}
          {subTab === 'channels' && (
            <button
              onClick={() => setEditingChannel(null)}
              className="pg-btn-primary px-3 py-1.5 rounded-lg text-xs font-semibold flex items-center gap-1.5 whitespace-nowrap"
            >
              <Plus className="w-3.5 h-3.5" /> {t('inc.addChannel')}
            </button>
          )}
        </div>
      </div>

      {/* TAB 1: INCIDENTS */}
      {subTab === 'incidents' && (
        <div className="space-y-5">
          {/* Unified Operational Posture Summary Ribbon */}
          <section className="pg-card pg-hero rounded-2xl overflow-hidden">
            <div className="grid grid-cols-1 lg:grid-cols-12 divide-y lg:divide-y-0 lg:divide-x divide-[var(--pg-border-subtle)]">
              <div className="lg:col-span-5 px-5 py-4 flex items-center gap-3.5">
                <div
                  className={`w-9 h-9 rounded-xl shrink-0 flex items-center justify-center ${
                    hasCritical
                      ? 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)]'
                      : hasActive
                        ? 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)]'
                        : 'bg-[var(--pg-ok-soft)] text-[var(--pg-ok)]'
                  }`}
                >
                  {hasCritical ? (
                    <ShieldAlert className="w-4 h-4" />
                  ) : hasActive ? (
                    <AlertTriangle className="w-4 h-4" />
                  ) : (
                    <CheckCircle2 className="w-4 h-4" />
                  )}
                </div>
                <div className="min-w-0">
                  <div className="text-[15px] font-semibold tracking-tight text-[var(--pg-text)] leading-snug">
                    {hasCritical
                      ? t('inc.hero.criticalTitle', { n: summary.critical })
                      : hasActive
                        ? t('inc.hero.activeTitle', { n: summary.active_total })
                        : t('inc.hero.healthyTitle')}
                  </div>
                  <div className="text-xs text-[var(--pg-text-secondary)] mt-0.5 tabular-nums leading-relaxed">
                    {hasActive
                      ? `${t('inc.kpi.openAcked', { open: summary.open, acked: summary.acknowledged })} · ${t('inc.kpi.warningActive', { n: summary.warning })}`
                      : t('inc.hero.healthySub')}
                  </div>
                </div>
              </div>

              <div className="lg:col-span-7 grid grid-cols-3 divide-x divide-[var(--pg-border-subtle)]">
                <div className="px-5 py-4">
                  <div className="text-[11px] font-medium text-[var(--pg-text-muted)]">
                    {t('inc.kpi.active')}
                  </div>
                  <div
                    className={`text-[30px] font-semibold tracking-tight tabular-nums mt-1 leading-tight ${
                      hasCritical
                        ? 'text-[var(--pg-danger)]'
                        : hasActive
                          ? 'text-[var(--pg-warn)]'
                          : 'text-[var(--pg-text)]'
                    }`}
                  >
                    {summary.active_total}
                  </div>
                  <div className="text-[11px] text-[var(--pg-text-muted)] mt-1 tabular-nums truncate">
                    {t('inc.kpi.openAcked', { open: summary.open, acked: summary.acknowledged })}
                  </div>
                </div>

                <div className="px-5 py-4">
                  <div className="text-[11px] font-medium text-[var(--pg-text-muted)]">
                    {t('inc.kpi.triggered24h')}
                  </div>
                  <div className="text-[30px] font-semibold tracking-tight tabular-nums text-[var(--pg-text)] mt-1 leading-tight">
                    {summary.triggered_24h}
                  </div>
                  <div className="text-[11px] text-[var(--pg-text-muted)] mt-1 truncate">
                    {t('inc.kpi.dedupEvents')}
                  </div>
                </div>

                <div className="px-5 py-4">
                  <div className="text-[11px] font-medium text-[var(--pg-text-muted)]">
                    {t('inc.kpi.avgMttr')}
                  </div>
                  <div className="text-[30px] font-semibold tracking-tight tabular-nums text-[var(--pg-text)] mt-1 leading-tight">
                    {summary.avg_mttr_24h_sec > 0 ? formatDurationSec(summary.avg_mttr_24h_sec) : '—'}
                  </div>
                  <div className="text-[11px] text-[var(--pg-text-muted)] mt-1 truncate">
                    {t('inc.kpi.mttrDesc')}
                  </div>
                </div>
              </div>
            </div>
          </section>

          {/* Unified Filter Toolbar + Incident Table */}
          <section className="pg-card rounded-2xl overflow-hidden">
            <div className="px-4 py-2.5 border-b border-[var(--pg-border-subtle)] flex flex-wrap items-center justify-between gap-3">
              <div className="inline-flex items-center gap-0.5 rounded-lg bg-[var(--pg-canvas)]/75 p-0.5 text-xs overflow-x-auto">
                {(['all', 'active', 'open', 'acknowledged', 'resolved'] as const).map((s) => {
                  const selected = statusFilter === s;
                  return (
                    <button
                      key={s}
                      onClick={() => setStatusFilter(s)}
                      className={`px-2.5 py-1 rounded-md transition-colors duration-150 whitespace-nowrap ${
                        selected
                          ? 'bg-[var(--pg-surface)] text-[var(--pg-text)] font-medium shadow-xs'
                          : 'text-[var(--pg-text-muted)] hover:text-[var(--pg-text-secondary)] font-normal'
                      }`}
                    >
                      {s === 'all' ? t('common.all') : statusLabel(s)}
                    </button>
                  );
                })}
              </div>

              <div className="flex items-center gap-3">
                <div className="inline-flex items-center gap-0.5 rounded-lg bg-[var(--pg-canvas)]/75 p-0.5 text-xs">
                  {(['all', 'critical', 'warning'] as const).map((sev) => {
                    const selected = severityFilter === sev;
                    return (
                      <button
                        key={sev}
                        onClick={() => setSeverityFilter(sev)}
                        className={`px-2.5 py-1 rounded-md transition-colors duration-150 whitespace-nowrap ${
                          selected
                            ? 'bg-[var(--pg-surface)] text-[var(--pg-text)] font-medium shadow-xs'
                            : 'text-[var(--pg-text-muted)] hover:text-[var(--pg-text-secondary)] font-normal'
                        }`}
                      >
                        {sev === 'all' ? t('inc.severityAll') : severityLabel(sev)}
                      </button>
                    );
                  })}
                </div>
                <span className="hidden sm:inline text-xs text-[var(--pg-text-secondary)] tabular-nums whitespace-nowrap">
                  {t('inc.resultCount', { n: incidents.length })}
                </span>
              </div>
            </div>

            {!loadingIncidents && incidents.length > 0 && (
              <div className="hidden lg:grid lg:grid-cols-[152px_minmax(0,1fr)_160px_176px] gap-4 px-5 py-2 border-b border-[var(--pg-border-subtle)] bg-[var(--pg-canvas)]/35 text-[11px] font-medium text-[var(--pg-text-muted)]">
                <div>{t('inc.col.status')}</div>
                <div>{t('inc.col.incident')}</div>
                <div>{t('inc.col.duration')}</div>
                <div className="text-right">{t('inc.col.triggered')}</div>
              </div>
            )}

            {loadingIncidents ? (
              <div className="py-12 text-center text-xs text-[var(--pg-text-secondary)]">
                {t('inc.loading')}
              </div>
            ) : incidents.length === 0 ? (
              <div className="py-12 px-6 text-center space-y-2">
                <CheckCircle2 className="w-7 h-7 text-[var(--pg-ok)] mx-auto" />
                <div className="text-sm font-medium text-[var(--pg-text)]">{t('inc.emptyTitle')}</div>
                <p className="text-xs text-[var(--pg-text-secondary)]">{t('inc.emptyDesc')}</p>
              </div>
            ) : (
              <div className="divide-y divide-[var(--pg-border-subtle)]">
                {incidents.map((inc) => {
                  const isBusy = busyId === inc.id;
                  const isResolved = inc.status === 'resolved';
                  const isCritical = inc.severity === 'critical';
                  const { title, summary: desc } = localizeIncidentText(inc, locale);
                  const ongoingSec = Math.max(0, nowUnix - inc.triggered_at);

                  return (
                    <div
                      key={inc.id}
                      onClick={() => onSelectIncident(inc.id)}
                      className={`group relative px-5 py-3.5 hover:bg-[var(--pg-surface-hover)] cursor-pointer transition-colors duration-150 grid grid-cols-1 lg:grid-cols-[152px_minmax(0,1fr)_160px_176px] gap-2.5 lg:gap-4 items-start lg:items-center ${
                        !isResolved
                          ? isCritical
                            ? 'before:absolute before:left-0 before:inset-y-2.5 before:w-[2.5px] before:rounded-r before:bg-[var(--pg-danger-solid)]'
                            : 'before:absolute before:left-0 before:inset-y-2.5 before:w-[2.5px] before:rounded-r before:bg-[var(--pg-warn-solid)]'
                          : ''
                      }`}
                    >
                      {/* Column 1: Status & Severity */}
                      <div className="flex lg:flex-col items-center lg:items-start gap-2.5 lg:gap-1 min-w-0">
                        {isResolved ? (
                          <>
                            <span className="inline-flex items-center gap-1.5 text-xs text-[var(--pg-text-secondary)] whitespace-nowrap">
                              <span className="w-1.5 h-1.5 rounded-full bg-[var(--pg-ok-solid)]/65 shrink-0" />
                              {statusLabel('resolved')}
                            </span>
                            <span className="inline-flex items-center gap-1.5 text-[11px] text-[var(--pg-text-secondary)] whitespace-nowrap">
                              <span
                                className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                                  isCritical
                                    ? 'bg-[var(--pg-danger-solid)]/60'
                                    : 'bg-[var(--pg-warn-solid)]/60'
                                }`}
                              />
                              {severityLabel(inc.severity)}
                            </span>
                          </>
                        ) : (
                          <>
                            <span
                              className={`inline-flex items-center gap-1.5 px-2 py-0.5 rounded-md text-[11px] font-medium whitespace-nowrap ${
                                inc.status === 'acknowledged'
                                  ? 'bg-[var(--pg-info-soft)] text-[var(--pg-info)]'
                                  : 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)]'
                              }`}
                            >
                              <span
                                className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                                  inc.status === 'acknowledged'
                                    ? 'bg-[var(--pg-info-solid)]'
                                    : 'bg-[var(--pg-danger-solid)]'
                                }`}
                              />
                              {statusLabel(inc.status)}
                            </span>
                            <span
                              className={`text-[11px] font-medium pl-0.5 whitespace-nowrap ${
                                isCritical ? 'text-[var(--pg-danger)]' : 'text-[var(--pg-warn)]'
                              }`}
                            >
                              {severityLabel(inc.severity)}
                            </span>
                          </>
                        )}
                      </div>

                      {/* Column 2: Uniform 2-Line Title + Entity & Summary */}
                      <div className="min-w-0 space-y-1">
                        <div
                          title={title}
                          className="text-[13.5px] font-medium truncate transition-colors duration-150 text-[var(--pg-text)]"
                        >
                          {title}
                        </div>
                        <div className="flex items-center gap-2 min-w-0">
                          <button
                            type="button"
                            onClick={(e) => jumpToEntity(e, inc)}
                            className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-[var(--pg-surface-elevated)]/85 hover:bg-[var(--pg-surface-elevated)] text-[11px] font-mono text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] transition-colors duration-150 shrink-0 whitespace-nowrap"
                          >
                            {entityTypeLabel(inc.entity_type)} · {inc.entity_name}
                            <ExternalLink className="w-2.5 h-2.5 opacity-70" />
                          </button>
                          <span
                            title={desc}
                            className={`text-xs truncate min-w-0 flex-1 transition-colors duration-150 ${
                              isResolved
                                ? 'text-[var(--pg-text-secondary)] group-hover:text-[var(--pg-text)]'
                                : 'text-[var(--pg-text-secondary)]'
                            }`}
                          >
                            {desc}
                          </span>
                        </div>
                      </div>

                      {/* Column 3: Duration / MTTR */}
                      <div className="flex lg:flex-col items-baseline lg:items-start gap-2 lg:gap-0.5 tabular-nums">
                        {isResolved ? (
                          <>
                            <span className="text-xs font-medium text-[var(--pg-text-secondary)] whitespace-nowrap">
                              {inc.mttr_sec !== undefined ? formatDurationSec(inc.mttr_sec) : '—'}
                            </span>
                            <span className="text-[11px] text-[var(--pg-text-secondary)] whitespace-nowrap">
                              {resolveReasonLabel(inc.resolve_reason)}
                            </span>
                          </>
                        ) : (
                          <span
                            className={`text-xs font-medium whitespace-nowrap ${
                              isCritical ? 'text-[var(--pg-danger)]' : 'text-[var(--pg-warn)]'
                            }`}
                          >
                            {t('inc.ongoingDur', { dur: formatDurationSec(ongoingSec) })}
                          </span>
                        )}
                      </div>

                      {/* Column 4: Triggered Time & Actions */}
                      <div className="flex lg:flex-col items-center lg:items-end justify-between lg:justify-center gap-2 lg:gap-1 tabular-nums">
                        <div className="text-left lg:text-right">
                          <div className="text-xs text-[var(--pg-text-secondary)] whitespace-nowrap">
                            {formatRelativeTime(inc.triggered_at)}
                          </div>
                          <div className="text-[11px] font-mono text-[var(--pg-text-secondary)] whitespace-nowrap mt-0.5">
                            {formatClock(inc.triggered_at, true)}
                          </div>
                        </div>

                        {!isResolved && (
                          <div className="flex items-center gap-1.5 mt-0.5">
                            {inc.status === 'open' && (
                              <button
                                type="button"
                                disabled={isBusy}
                                onClick={(e) => handleAck(e, inc.id)}
                                className="px-2.5 py-1 rounded-md border border-[var(--pg-border-strong)] text-[11px] font-medium text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-elevated)] disabled:opacity-40 transition-colors duration-150 whitespace-nowrap"
                              >
                                {t('inc.ack')}
                              </button>
                            )}
                            <button
                              type="button"
                              disabled={isBusy}
                              onClick={(e) => handleResolve(e, inc.id)}
                              className="px-2.5 py-1 rounded-md bg-[var(--pg-ok-soft)] border border-[var(--pg-ok-border)] text-[11px] font-medium text-[var(--pg-ok)] disabled:opacity-40 transition-colors duration-150 whitespace-nowrap"
                            >
                              {t('inc.resolve')}
                            </button>
                          </div>
                        )}
                      </div>
                    </div>
                  );
                })}
              </div>
            )}
          </section>
        </div>
      )}

      {/* TAB 2: RULES */}
      {subTab === 'rules' && (
        <section className="pg-card rounded-2xl divide-y divide-[var(--pg-border-subtle)] overflow-hidden">
          {rules.length === 0 ? (
            <div className="p-10 text-center text-xs text-[var(--pg-text-muted)]">
              {t('inc.rulesEmpty')}
            </div>
          ) : (
            rules.map((r) => (
              <div
                key={r.id}
                className="px-5 py-3.5 hover:bg-[var(--pg-surface-hover)] transition-colors duration-150 flex flex-col sm:flex-row sm:items-center justify-between gap-3"
              >
                <div className="min-w-0 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span
                      className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                        !r.enabled
                          ? 'bg-[var(--pg-text-muted)]/40'
                          : r.severity === 'critical'
                            ? 'bg-[var(--pg-danger-solid)]'
                            : 'bg-[var(--pg-warn-solid)]'
                      }`}
                    />
                    <span
                      className={`text-[13.5px] font-medium ${
                        r.enabled ? 'text-[var(--pg-text)]' : 'text-[var(--pg-text-muted)]'
                      }`}
                    >
                      {localizeRuleName(r, locale)}
                    </span>
                    <span
                      title={ruleTypeLabel(r.rule_type)}
                      className="px-1.5 py-0.5 rounded bg-[var(--pg-surface-elevated)] text-[10px] font-mono text-[var(--pg-text-secondary)] whitespace-nowrap"
                    >
                      {ruleTypeShortCode(r.rule_type)}
                    </span>
                    <span
                      className={`text-[11px] font-medium whitespace-nowrap ${
                        r.severity === 'critical' ? 'text-[var(--pg-danger)]' : 'text-[var(--pg-warn)]'
                      }`}
                    >
                      {severityLabel(r.severity)}
                    </span>
                    {r.builtin && (
                      <span className="px-1.5 py-0.5 rounded bg-[var(--pg-surface-elevated)] text-[var(--pg-text-muted)] text-[10px] whitespace-nowrap">
                        {t('inc.builtin')}
                      </span>
                    )}
                  </div>
                  <div className="text-xs text-[var(--pg-text-muted)] font-mono tabular-nums flex flex-wrap gap-x-3 gap-y-0.5 pl-3.5">
                    {r.threshold > 0 && (
                      <span>
                        {t('inc.ruleThreshold', {
                          val: `${r.threshold}${r.rule_type === 'probe_ssl' ? 'd' : r.rule_type === 'router_conntrack' ? '' : '%'}`,
                        })}
                      </span>
                    )}
                    <span>{t('inc.ruleFor', { sec: r.duration_sec })}</span>
                    <span>
                      {r.channel_ids.length > 0
                        ? t('inc.ruleChannelsSelected', { n: r.channel_ids.length })
                        : t('inc.ruleChannelsAll')}
                    </span>
                  </div>
                </div>

                <div className="flex items-center gap-1.5 shrink-0">
                  <button
                    onClick={() => handleToggleRule(r)}
                    className={`px-2.5 py-1 rounded-md text-xs font-medium transition-colors duration-150 whitespace-nowrap ${
                      r.enabled
                        ? 'bg-[var(--pg-ok-soft)] text-[var(--pg-ok)] border border-[var(--pg-ok-border)]'
                        : 'bg-[var(--pg-surface-elevated)] text-[var(--pg-text-muted)] hover:text-[var(--pg-text-secondary)]'
                    }`}
                  >
                    {r.enabled ? t('common.enabled') : t('common.disabled')}
                  </button>
                  <button
                    onClick={() => setEditingRule(r)}
                    className="p-1.5 rounded-md text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-elevated)] transition-colors duration-150"
                    title={t('common.edit')}
                  >
                    <Edit3 className="w-3.5 h-3.5" />
                  </button>
                  <button
                    onClick={() => handleDeleteRule(r.id)}
                    className="p-1.5 rounded-md text-[var(--pg-text-muted)] hover:text-[var(--pg-danger)] hover:bg-[var(--pg-surface-elevated)] transition-colors duration-150"
                    title={t('common.delete')}
                  >
                    <Trash2 className="w-3.5 h-3.5" />
                  </button>
                </div>
              </div>
            ))
          )}
        </section>
      )}

      {/* TAB 3: CHANNELS */}
      {subTab === 'channels' && (
        <div className="space-y-3">
          {channels.length === 0 ? (
            <div className="pg-card rounded-2xl p-12 text-center space-y-3">
              <div className="w-11 h-11 rounded-2xl bg-[var(--pg-accent-soft)] border border-[var(--pg-accent-border)] text-[var(--pg-accent)] flex items-center justify-center mx-auto">
                <Bell className="w-5 h-5" />
              </div>
              <div className="text-sm font-semibold text-[var(--pg-text)]">
                {t('inc.channelsEmptyTitle')}
              </div>
              <p className="text-xs text-[var(--pg-text-muted)] max-w-md mx-auto">
                {t('inc.channelsEmptyDesc')}
              </p>
              <button
                onClick={() => setEditingChannel(null)}
                className="pg-btn-primary inline-flex items-center gap-1.5 px-4 py-2 rounded-lg text-xs font-semibold whitespace-nowrap"
              >
                <Plus className="w-3.5 h-3.5" /> {t('inc.addFirstChannel')}
              </button>
            </div>
          ) : (
            <section className="pg-card rounded-2xl divide-y divide-[var(--pg-border-subtle)] overflow-hidden">
              {channels.map((ch) => {
                const fb = testFeedback[ch.id];
                const endpoint =
                  ch.config.url_display ||
                  ch.config.webhook_url_display ||
                  (ch.type === 'telegram' ? `chat_id: ${ch.config.chat_id || '-'}` : '');
                return (
                  <div
                    key={ch.id}
                    className="px-5 py-3.5 hover:bg-[var(--pg-surface-hover)] transition-colors duration-150 space-y-2"
                  >
                    <div className="flex flex-col sm:flex-row sm:items-center justify-between gap-3">
                      <div className="min-w-0 space-y-1">
                        <div className="flex flex-wrap items-center gap-2">
                          <span
                            className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                              !ch.enabled
                                ? 'bg-[var(--pg-text-muted)]/40'
                                : ch.last_status === 'failed'
                                  ? 'bg-[var(--pg-danger-solid)]'
                                  : 'bg-[var(--pg-ok-solid)]'
                            }`}
                          />
                          <span className="text-[13.5px] font-medium text-[var(--pg-text)]">
                            {ch.name}
                          </span>
                          <span className="px-1.5 py-0.5 rounded bg-[var(--pg-surface-elevated)] text-[10px] font-mono text-[var(--pg-text-secondary)] whitespace-nowrap">
                            {channelTypeLabel(ch.type)}
                          </span>
                          <span className="text-[11px] text-[var(--pg-text-muted)]">
                            {t('inc.minSeverity', { sev: severityLabel(ch.min_severity) })}
                          </span>
                          {(ch.has_proxy || ch.use_default_proxy) && (
                            <span className="px-1.5 py-0.5 rounded bg-[var(--pg-info-soft)] border border-[var(--pg-info-border)] text-[10px] font-mono text-[var(--pg-info)] whitespace-nowrap">
                              {ch.has_proxy ? ch.proxy_scheme.toUpperCase() || 'PROXY' : t('monitors.defaultProxy')}
                            </span>
                          )}
                        </div>
                        <div className="text-xs font-mono text-[var(--pg-text-muted)] truncate pl-3.5">
                          {endpoint}
                        </div>
                        {ch.last_sent_at > 0 && (
                          <div className="text-[11px] flex flex-wrap items-center gap-2 pl-3.5 tabular-nums">
                            <span className={ch.last_status === 'ok' ? 'text-[var(--pg-ok)]' : 'text-[var(--pg-danger)]'}>
                              {t('inc.lastDelivery', {
                                status: ch.last_status || '-',
                                time: formatRelativeTime(ch.last_sent_at),
                              })}
                            </span>
                            {ch.last_error && (
                              <span className="font-mono text-[var(--pg-danger)] truncate max-w-md">
                                {ch.last_error}
                              </span>
                            )}
                          </div>
                        )}
                      </div>

                      <div className="flex items-center gap-1.5 shrink-0">
                        <button
                          onClick={() => handleTestChannel(ch.id)}
                          disabled={busyId === ch.id}
                          className="px-2.5 py-1 rounded-md border border-[var(--pg-border-strong)] text-xs text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-elevated)] flex items-center gap-1 disabled:opacity-40 transition-colors duration-150 whitespace-nowrap"
                        >
                          <Send className="w-3 h-3" />
                          {busyId === ch.id ? t('inc.sending') : t('inc.sendTest')}
                        </button>
                        <button
                          onClick={() => handleToggleChannel(ch)}
                          className={`px-2.5 py-1 rounded-md text-xs font-medium transition-colors duration-150 whitespace-nowrap ${
                            ch.enabled
                              ? 'bg-[var(--pg-ok-soft)] text-[var(--pg-ok)] border border-[var(--pg-ok-border)]'
                              : 'bg-[var(--pg-surface-elevated)] text-[var(--pg-text-muted)] hover:text-[var(--pg-text-secondary)]'
                          }`}
                        >
                          {ch.enabled ? t('common.enabled') : t('common.disabled')}
                        </button>
                        <button
                          onClick={() => setEditingChannel(ch)}
                          className="p-1.5 rounded-md text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-elevated)] transition-colors duration-150"
                          title={t('common.edit')}
                        >
                          <Edit3 className="w-3.5 h-3.5" />
                        </button>
                        <button
                          onClick={() => handleDeleteChannel(ch.id)}
                          className="p-1.5 rounded-md text-[var(--pg-text-muted)] hover:text-[var(--pg-danger)] hover:bg-[var(--pg-surface-elevated)] transition-colors duration-150"
                          title={t('common.delete')}
                        >
                          <Trash2 className="w-3.5 h-3.5" />
                        </button>
                      </div>
                    </div>

                    {fb && (
                      <div
                        className={`rounded-lg px-3 py-1.5 text-xs flex items-center gap-2 ml-3.5 border ${
                          fb.ok
                            ? 'bg-[var(--pg-ok-soft)] border-[var(--pg-ok-border)] text-[var(--pg-ok)]'
                            : 'bg-[var(--pg-danger-soft)] border-[var(--pg-danger-border)] text-[var(--pg-danger)]'
                        }`}
                      >
                        {fb.ok ? <Check className="w-3.5 h-3.5" /> : <XCircle className="w-3.5 h-3.5" />}
                        <span className="font-mono break-all">{fb.msg}</span>
                      </div>
                    )}
                  </div>
                );
              })}
            </section>
          )}
        </div>
      )}

      {/* TAB 4: SILENCES */}
      {subTab === 'silences' && (
        <div className="space-y-4">
          <form
            onSubmit={handleCreateGlobalSilence}
            className="pg-card rounded-2xl p-4 flex flex-col sm:flex-row items-stretch sm:items-end gap-3"
          >
            <div className="flex-1">
              <label className="block text-[11px] font-medium text-[var(--pg-text-muted)] mb-1.5">
                {t('inc.newGlobalSilence')}
              </label>
              <input
                type="text"
                placeholder={t('inc.silencePlaceholder')}
                value={newSilName}
                onChange={(e) => setNewSilName(e.target.value)}
                className="pg-input w-full rounded-lg px-3 py-1.5 text-xs"
              />
            </div>
            <div className="w-full sm:w-36">
              <label className="block text-[11px] font-medium text-[var(--pg-text-muted)] mb-1.5">
                {t('inc.duration')}
              </label>
              <select
                value={newSilDuration}
                onChange={(e) => setNewSilDuration(Number(e.target.value))}
                className="pg-input w-full rounded-lg px-3 py-1.5 text-xs"
              >
                <option value={60}>{t('inc.dur1h')}</option>
                <option value={240}>{t('inc.dur4h')}</option>
                <option value={1440}>{t('inc.dur24h')}</option>
                <option value={4320}>{t('inc.dur3d')}</option>
              </select>
            </div>
            <div className="flex-1">
              <label className="block text-[11px] font-medium text-[var(--pg-text-muted)] mb-1.5">
                {t('inc.commentOptional')}
              </label>
              <input
                type="text"
                placeholder={t('inc.reasonPlaceholder')}
                value={newSilComment}
                onChange={(e) => setNewSilComment(e.target.value)}
                className="pg-input w-full rounded-lg px-3 py-1.5 text-xs"
              />
            </div>
            <button
              type="submit"
              disabled={creatingSil}
              className="px-3.5 py-1.5 rounded-lg bg-[var(--pg-warn-solid)] text-[var(--pg-warn-fg)] text-xs font-semibold flex items-center justify-center gap-1.5 shrink-0 transition-colors duration-150 whitespace-nowrap"
            >
              <BellOff className="w-3.5 h-3.5" />
              {creatingSil ? t('common.creating') : t('inc.createSilence')}
            </button>
          </form>

          <section className="pg-card rounded-2xl divide-y divide-[var(--pg-border-subtle)] overflow-hidden">
            {silences.length === 0 ? (
              <div className="p-10 text-center text-xs text-[var(--pg-text-muted)]">
                {t('inc.silencesEmpty')}
              </div>
            ) : (
              silences.map((sil) => {
                const active = sil.starts_at <= nowUnix && sil.ends_at > nowUnix;
                return (
                  <div
                    key={sil.id}
                    className="px-5 py-3.5 hover:bg-[var(--pg-surface-hover)] transition-colors duration-150 flex items-center justify-between gap-3"
                  >
                    <div className="min-w-0 space-y-0.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <span
                          className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                            active ? 'bg-[var(--pg-warn-solid)]' : 'bg-[var(--pg-text-muted)]/40'
                          }`}
                        />
                        <span
                          className={`text-[13.5px] font-medium ${
                            active ? 'text-[var(--pg-text)]' : 'text-[var(--pg-text-secondary)]'
                          }`}
                        >
                          {sil.name}
                        </span>
                        <span
                          className={`px-1.5 py-0.5 rounded text-[10px] font-mono tabular-nums whitespace-nowrap ${
                            active
                              ? 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)] border border-[var(--pg-warn-border)]'
                              : 'bg-[var(--pg-surface-elevated)] text-[var(--pg-text-muted)]'
                          }`}
                        >
                          {active
                            ? t('inc.silenceActiveLeft', { left: formatDurationSec(sil.ends_at - nowUnix) })
                            : statusLabel('expired')}
                        </span>
                        <span className="px-1.5 py-0.5 rounded bg-[var(--pg-surface-elevated)] text-[10px] font-mono text-[var(--pg-text-secondary)] whitespace-nowrap">
                          {sil.entity_type
                            ? `${entityTypeLabel(sil.entity_type)}${sil.entity_id ? `:${sil.entity_id}` : ''}`
                            : t('inc.silenceGlobal')}
                        </span>
                      </div>
                      <div className="text-xs text-[var(--pg-text-muted)] tabular-nums pl-3.5">
                        {t('inc.silenceUntil', {
                          time: formatClock(sil.ends_at, true),
                          actor: sil.created_by || 'admin',
                        })}
                        {sil.comment ? ` · ${sil.comment}` : ''}
                      </div>
                    </div>
                    <button
                      onClick={() => handleDeleteSilence(sil.id)}
                      className="p-1.5 rounded-md text-[var(--pg-text-muted)] hover:text-[var(--pg-danger)] hover:bg-[var(--pg-surface-elevated)] transition-colors duration-150"
                      title={t('common.delete')}
                    >
                      <Trash2 className="w-3.5 h-3.5" />
                    </button>
                  </div>
                );
              })
            )}
          </section>
        </div>
      )}

      {editingRule !== undefined && (
        <RuleFormModal
          existing={editingRule}
          channels={channels}
          onClose={() => setEditingRule(undefined)}
          onSaved={loadRules}
        />
      )}

      {editingChannel !== undefined && (
        <ChannelFormModal
          existing={editingChannel}
          defaultProxyConfigured={defaultProxyConfigured}
          defaultProxyDisplay={defaultProxyDisplay}
          onClose={() => setEditingChannel(undefined)}
          onSaved={loadChannels}
        />
      )}
    </div>
  );
}
