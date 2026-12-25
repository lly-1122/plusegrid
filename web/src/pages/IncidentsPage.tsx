import React, { useCallback, useEffect, useMemo, useState } from 'react';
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
import {
  Button,
  ConfirmDialog,
  EmptyState,
  IconButton,
  Modal,
  PageHeader,
  SearchInput,
  Segmented,
  Switch,
  Toolbar,
  UnderlineTabs,
} from '../components/ui';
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
  networkDeviceIds: Set<string>;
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

type PendingConfirm =
  | null
  | { kind: 'rule'; id: string; name: string }
  | { kind: 'channel'; id: string; name: string }
  | { kind: 'silence'; id: string; name: string };

export function IncidentsPage({
  liveTick,
  networkDeviceIds,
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
  const [search, setSearch] = useState('');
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
  const [showCreateSilence, setShowCreateSilence] = useState(false);
  const [newSilName, setNewSilName] = useState('');
  const [newSilDuration, setNewSilDuration] = useState(60);
  const [newSilComment, setNewSilComment] = useState('');
  const [creatingSil, setCreatingSil] = useState(false);

  const [pendingConfirm, setPendingConfirm] = useState<PendingConfirm>(null);
  const [confirmBusy, setConfirmBusy] = useState(false);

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

  const filteredIncidents = useMemo(() => {
    const q = search.trim().toLowerCase();
    if (!q) return incidents;
    return incidents.filter((inc) => {
      const isNet = inc.entity_type === 'host' && networkDeviceIds.has(inc.entity_id);
      const loc = localizeIncidentText(inc, locale, isNet);
      return (
        loc.title.toLowerCase().includes(q) ||
        loc.summary.toLowerCase().includes(q) ||
        inc.entity_name.toLowerCase().includes(q) ||
        inc.title.toLowerCase().includes(q)
      );
    });
  }, [incidents, search, networkDeviceIds, locale]);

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

  const handleToggleChannel = async (ch: NotificationChannel) => {
    await api.updateAlertChannel(ch.id, { enabled: !ch.enabled });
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
      setNewSilDuration(60);
      setShowCreateSilence(false);
      await loadSilences();
      onChanged();
    } finally {
      setCreatingSil(false);
    }
  };

  const executeConfirm = async () => {
    if (!pendingConfirm) return;
    setConfirmBusy(true);
    try {
      if (pendingConfirm.kind === 'rule') {
        await api.deleteAlertRule(pendingConfirm.id);
        await loadRules();
      } else if (pendingConfirm.kind === 'channel') {
        await api.deleteAlertChannel(pendingConfirm.id);
        await loadChannels();
      } else if (pendingConfirm.kind === 'silence') {
        await api.deleteSilence(pendingConfirm.id);
        await loadSilences();
        onChanged();
      }
      setPendingConfirm(null);
    } finally {
      setConfirmBusy(false);
    }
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

  // Single contextual primary CTA in PageHeader (hidden on empty states that show their own CTA)
  const pageHeaderAction =
    subTab === 'rules' ? (
      <Button variant="primary" size="md" icon={<Plus className="w-3.5 h-3.5" />} onClick={() => setEditingRule(null)}>
        {t('inc.addRule')}
      </Button>
    ) : subTab === 'channels' && channels.length > 0 ? (
      <Button variant="primary" size="md" icon={<Plus className="w-3.5 h-3.5" />} onClick={() => setEditingChannel(null)}>
        {t('inc.addChannel')}
      </Button>
    ) : subTab === 'silences' && silences.length > 0 ? (
      <Button variant="primary" size="md" icon={<Plus className="w-3.5 h-3.5" />} onClick={() => setShowCreateSilence(true)}>
        {t('inc.addSilence')}
      </Button>
    ) : undefined;

  return (
    <div className="max-w-[1380px] mx-auto space-y-5">
      <PageHeader
        compact
        title={t('nav.incidents')}
        subtitle={t('page.sub.incidents')}
        actions={pageHeaderAction}
      />

      {/* Gliding Underline Sub-Tabs */}
      <UnderlineTabs
        value={subTab}
        onChange={setSubTab}
        items={[
          {
            id: 'incidents',
            label: t('inc.tab.incidents'),
            badge:
              summary.active_total > 0 ? (
                <span
                  className={`px-1.5 py-0.5 rounded-full text-[11px] font-mono font-semibold tabular-nums leading-none ${
                    hasCritical
                      ? 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)]'
                      : 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)]'
                  }`}
                >
                  {summary.active_total}
                </span>
              ) : undefined,
          },
          { id: 'rules', label: t('inc.tab.rules') },
          { id: 'channels', label: t('inc.tab.channels') },
          { id: 'silences', label: t('inc.tab.silences') },
        ]}
      />

      {/* TAB 1: INCIDENTS */}
      {subTab === 'incidents' && (
        <div className="space-y-5">
          {/* Deduplicated Operational Posture Summary Ribbon (no repeated active KPI) */}
          <section className="pg-card pg-hero rounded-2xl overflow-hidden">
            <div className="grid grid-cols-1 lg:grid-cols-12 divide-y lg:divide-y-0 lg:divide-x divide-[var(--pg-border-subtle)]">
              <div className="lg:col-span-7 px-5 py-4 flex items-center gap-3.5">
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

              <div className="lg:col-span-5 grid grid-cols-2 divide-x divide-[var(--pg-border-subtle)]">
                <div className="px-5 py-4">
                  <div className="text-[11px] font-medium text-[var(--pg-text-muted)]">
                    {t('inc.kpi.triggered24h')}
                  </div>
                  <div className="text-2xl font-semibold tracking-tight tabular-nums text-[var(--pg-text)] mt-1 leading-tight">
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
                  <div className="text-2xl font-semibold tracking-tight tabular-nums text-[var(--pg-text)] mt-1 leading-tight">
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
            <Toolbar
              left={
                <>
                  <SearchInput
                    value={search}
                    onChange={setSearch}
                    placeholder={t('inc.searchPlaceholder')}
                    className="w-full sm:w-56"
                  />
                  <Segmented
                    size="md"
                    value={statusFilter}
                    onChange={setStatusFilter}
                    options={(['all', 'active', 'open', 'acknowledged', 'resolved'] as const).map((s) => ({
                      value: s,
                      label: s === 'all' ? t('common.all') : statusLabel(s),
                    }))}
                  />
                </>
              }
              right={
                <>
                  <Segmented
                    size="md"
                    value={severityFilter}
                    onChange={setSeverityFilter}
                    options={(['all', 'critical', 'warning'] as const).map((sev) => ({
                      value: sev,
                      label: sev === 'all' ? t('inc.severityAll') : severityLabel(sev),
                    }))}
                  />
                  <span className="hidden sm:inline text-xs text-[var(--pg-text-muted)] tabular-nums whitespace-nowrap">
                    {t('inc.resultCount', { n: filteredIncidents.length })}
                  </span>
                </>
              }
            />

            {!loadingIncidents && filteredIncidents.length > 0 && (
              <div className="hidden lg:grid lg:grid-cols-[100px_minmax(0,1fr)_96px_104px_184px] gap-3 px-5 py-2 border-b border-[var(--pg-border-subtle)] bg-[var(--pg-canvas)]/35 text-[11px] font-medium text-[var(--pg-text-muted)]">
                <div>{t('inc.col.status')}</div>
                <div>{t('inc.col.incident')}</div>
                <div>{t('inc.col.duration')}</div>
                <div className="text-right">{t('inc.col.triggered')}</div>
                <div className="text-right">{t('inc.col.actions')}</div>
              </div>
            )}

            {loadingIncidents ? (
              <div className="py-12 text-center text-xs text-[var(--pg-text-secondary)]">
                {t('inc.loading')}
              </div>
            ) : filteredIncidents.length === 0 ? (
              <EmptyState
                compact
                icon={<CheckCircle2 className="w-5 h-5 text-[var(--pg-ok)]" />}
                title={t('inc.emptyTitle')}
                description={t('inc.emptyDesc')}
              />
            ) : (
              <div className="divide-y divide-[var(--pg-border-subtle)]">
                {filteredIncidents.map((inc) => {
                  const isBusy = busyId === inc.id;
                  const isResolved = inc.status === 'resolved';
                  const isCritical = inc.severity === 'critical';
                  const isNet = inc.entity_type === 'host' && networkDeviceIds.has(inc.entity_id);
                  const { title, summary: desc } = localizeIncidentText(inc, locale, isNet);
                  const ongoingSec = Math.max(0, nowUnix - inc.triggered_at);

                  return (
                    <div
                      key={inc.id}
                      onClick={() => onSelectIncident(inc.id)}
                      className={`group relative px-5 py-3.5 hover:bg-[var(--pg-surface-hover)] cursor-pointer transition-colors duration-150 grid grid-cols-1 lg:grid-cols-[100px_minmax(0,1fr)_96px_104px_184px] gap-2.5 lg:gap-3 items-start lg:items-center ${
                        !isResolved
                          ? isCritical
                            ? 'before:absolute before:left-0 before:inset-y-2.5 before:w-[2.5px] before:rounded-r before:bg-[var(--pg-danger-solid)]'
                            : 'before:absolute before:left-0 before:inset-y-2.5 before:w-[2.5px] before:rounded-r before:bg-[var(--pg-warn-solid)]'
                          : ''
                      }`}
                    >
                      {/* Column 1: Status & Severity */}
                      <div className="flex lg:flex-col items-center lg:items-start gap-2 lg:gap-1 min-w-0">
                        {isResolved ? (
                          <>
                            <span className="inline-flex items-center gap-1.5 text-xs text-[var(--pg-text-secondary)] whitespace-nowrap">
                              <span className="w-1.5 h-1.5 rounded-full bg-[var(--pg-ok-solid)]/65 shrink-0" />
                              {statusLabel('resolved')}
                            </span>
                            <span className="inline-flex items-center gap-1.5 text-[11px] text-[var(--pg-text-muted)] whitespace-nowrap">
                              <span
                                className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                                  isCritical ? 'bg-[var(--pg-danger-solid)]/60' : 'bg-[var(--pg-warn-solid)]/60'
                                }`}
                              />
                              {severityLabel(inc.severity)}
                            </span>
                          </>
                        ) : (
                          <>
                            <span
                              className={`inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full text-[11px] font-medium whitespace-nowrap ${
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
                              className={`text-[11px] font-medium pl-1 whitespace-nowrap ${
                                isCritical ? 'text-[var(--pg-danger)]' : 'text-[var(--pg-warn)]'
                              }`}
                            >
                              {severityLabel(inc.severity)}
                            </span>
                          </>
                        )}
                      </div>

                      {/* Column 2: Strict Uniform 2-Line Layout (Line 1: Title; Line 2: Entity Chip + Summary) */}
                      <div className="min-w-0 space-y-1">
                        <div
                          title={title}
                          className="text-[13.5px] font-medium text-[var(--pg-text)] truncate leading-snug"
                        >
                          {title}
                        </div>
                        <div className="flex items-center gap-2 min-w-0">
                          <button
                            type="button"
                            onClick={(e) => jumpToEntity(e, inc)}
                            className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-[var(--pg-surface-elevated)] hover:bg-[var(--pg-border)]/60 text-[11px] font-mono text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] transition-colors duration-150 shrink-0 whitespace-nowrap max-w-[220px]"
                          >
                            <span className="truncate">
                              {entityTypeLabel(isNet ? 'network' : inc.entity_type)} · {inc.entity_name}
                            </span>
                            <ExternalLink className="w-2.5 h-2.5 opacity-70 shrink-0" />
                          </button>
                          <span
                            title={desc}
                            className="text-xs text-[var(--pg-text-secondary)] truncate min-w-0 flex-1"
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
                            <span className="text-[11px] text-[var(--pg-text-muted)] whitespace-nowrap">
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

                      {/* Column 4: Triggered Time */}
                      <div className="text-left lg:text-right tabular-nums">
                        <div className="text-xs text-[var(--pg-text-secondary)] whitespace-nowrap">
                          {formatRelativeTime(inc.triggered_at)}
                        </div>
                        <div className="text-[11px] font-mono text-[var(--pg-text-muted)] whitespace-nowrap mt-0.5">
                          {formatClock(inc.triggered_at, true)}
                        </div>
                      </div>

                      {/* Column 5: Dedicated Actions Column (uniform 28px Button sm) */}
                      <div
                        className="flex items-center justify-start lg:justify-end gap-1.5"
                        onClick={(e) => e.stopPropagation()}
                      >
                        {!isResolved ? (
                          <>
                            {inc.status === 'open' && (
                              <Button
                                variant="secondary"
                                size="sm"
                                disabled={isBusy}
                                onClick={(e) => handleAck(e, inc.id)}
                              >
                                {t('inc.acknowledge')}
                              </Button>
                            )}
                            <Button
                              variant="primary"
                              size="sm"
                              disabled={isBusy}
                              onClick={(e) => handleResolve(e, inc.id)}
                            >
                              {t('inc.resolve')}
                            </Button>
                          </>
                        ) : (
                          <span className="text-[11px] text-[var(--pg-text-muted)]">—</span>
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
            <EmptyState
              icon={<AlertTriangle className="w-5 h-5" />}
              title={t('inc.tab.rules')}
              description={t('inc.rulesEmpty')}
            />
          ) : (
            rules.map((r) => {
              const displayName = localizeRuleName(r, locale);
              return (
                <div
                  key={r.id}
                  className="px-5 py-3.5 hover:bg-[var(--pg-surface-hover)] transition-colors duration-150 flex flex-col sm:flex-row sm:items-center justify-between gap-3"
                >
                  <div className="min-w-0 space-y-1">
                    <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1">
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
                        className={`text-[13.5px] font-medium leading-snug pr-0.5 ${
                          r.enabled ? 'text-[var(--pg-text)]' : 'text-[var(--pg-text-muted)]'
                        }`}
                      >
                        {displayName}
                      </span>
                      <span
                        title={ruleTypeLabel(r.rule_type)}
                        className="px-2 py-0.5 rounded-full bg-[var(--pg-surface-elevated)] text-[10.5px] font-mono text-[var(--pg-text-secondary)] whitespace-nowrap shrink-0"
                      >
                        {ruleTypeShortCode(r.rule_type)}
                      </span>
                      <span
                        className={`text-[11px] font-medium whitespace-nowrap shrink-0 ${
                          r.severity === 'critical' ? 'text-[var(--pg-danger)]' : 'text-[var(--pg-warn)]'
                        }`}
                      >
                        {severityLabel(r.severity)}
                      </span>
                      {r.builtin && (
                        <span className="px-1.5 py-0.5 rounded-full bg-[var(--pg-surface-elevated)] text-[var(--pg-text-muted)] text-[10px] whitespace-nowrap shrink-0">
                          {t('inc.builtin')}
                        </span>
                      )}
                    </div>
                    <div className="text-xs text-[var(--pg-text-muted)] font-mono tabular-nums flex flex-wrap gap-x-3 gap-y-0.5 pl-4">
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

                  <div className="flex items-center gap-2 shrink-0">
                    <Switch
                      checked={r.enabled}
                      onChange={() => handleToggleRule(r)}
                      label={displayName}
                    />
                    <IconButton
                      label={t('common.edit')}
                      variant="ghost"
                      size="sm"
                      icon={<Edit3 className="w-3.5 h-3.5" />}
                      onClick={() => setEditingRule(r)}
                    />
                    <IconButton
                      label={t('common.delete')}
                      variant="ghost"
                      size="sm"
                      dangerHover
                      icon={<Trash2 className="w-3.5 h-3.5" />}
                      onClick={() => setPendingConfirm({ kind: 'rule', id: r.id, name: displayName })}
                    />
                  </div>
                </div>
              );
            })
          )}
        </section>
      )}

      {/* TAB 3: CHANNELS */}
      {subTab === 'channels' && (
        <section className="pg-card rounded-2xl divide-y divide-[var(--pg-border-subtle)] overflow-hidden">
          {channels.length === 0 ? (
            <EmptyState
              icon={<Bell className="w-5 h-5" />}
              title={t('inc.channelsEmptyTitle')}
              description={t('inc.channelsEmptyDesc')}
              action={
                <Button
                  variant="primary"
                  size="md"
                  icon={<Plus className="w-3.5 h-3.5" />}
                  onClick={() => setEditingChannel(null)}
                >
                  {t('inc.addFirstChannel')}
                </Button>
              }
            />
          ) : (
            channels.map((ch) => {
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
                        <span className="text-[13.5px] font-medium text-[var(--pg-text)]">{ch.name}</span>
                        <span className="px-2 py-0.5 rounded-full bg-[var(--pg-surface-elevated)] text-[10.5px] font-mono text-[var(--pg-text-secondary)] whitespace-nowrap">
                          {channelTypeLabel(ch.type)}
                        </span>
                        <span className="text-[11px] text-[var(--pg-text-muted)]">
                          {t('inc.minSeverity', { sev: severityLabel(ch.min_severity) })}
                        </span>
                        {(ch.has_proxy || ch.use_default_proxy) && (
                          <span className="px-2 py-0.5 rounded-full bg-[var(--pg-info-soft)] border border-[var(--pg-info-border)] text-[10px] font-mono text-[var(--pg-info)] whitespace-nowrap">
                            {ch.has_proxy ? ch.proxy_scheme.toUpperCase() || 'PROXY' : t('monitors.defaultProxy')}
                          </span>
                        )}
                      </div>
                      <div className="text-xs font-mono text-[var(--pg-text-muted)] truncate pl-3.5">{endpoint}</div>
                      {ch.last_sent_at > 0 && (
                        <div className="text-[11px] flex flex-wrap items-center gap-2 pl-3.5 tabular-nums">
                          <span className={ch.last_status === 'ok' ? 'text-[var(--pg-ok)]' : 'text-[var(--pg-danger)]'}>
                            {t('inc.lastDelivery', {
                              status: ch.last_status || '-',
                              time: formatRelativeTime(ch.last_sent_at),
                            })}
                          </span>
                          {ch.last_error && (
                            <span className="font-mono text-[var(--pg-danger)] truncate max-w-md">{ch.last_error}</span>
                          )}
                        </div>
                      )}
                    </div>

                    <div className="flex items-center gap-2 shrink-0">
                      <Button
                        variant="secondary"
                        size="sm"
                        loading={busyId === ch.id}
                        icon={<Send className="w-3 h-3" />}
                        onClick={() => handleTestChannel(ch.id)}
                      >
                        {t('inc.sendTest')}
                      </Button>
                      <Switch
                        checked={ch.enabled}
                        onChange={() => handleToggleChannel(ch)}
                        label={ch.name}
                      />
                      <IconButton
                        label={t('common.edit')}
                        variant="ghost"
                        size="sm"
                        icon={<Edit3 className="w-3.5 h-3.5" />}
                        onClick={() => setEditingChannel(ch)}
                      />
                      <IconButton
                        label={t('common.delete')}
                        variant="ghost"
                        size="sm"
                        dangerHover
                        icon={<Trash2 className="w-3.5 h-3.5" />}
                        onClick={() => setPendingConfirm({ kind: 'channel', id: ch.id, name: ch.name })}
                      />
                    </div>
                  </div>

                  {fb && (
                    <div
                      className={`rounded-[6px] px-3 py-1.5 text-xs flex items-center gap-2 ml-3.5 border ${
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
            })
          )}
        </section>
      )}

      {/* TAB 4: SILENCES (Modal creation, unified EmptyState, clean early-end action) */}
      {subTab === 'silences' && (
        <section className="pg-card rounded-2xl divide-y divide-[var(--pg-border-subtle)] overflow-hidden">
          {silences.length === 0 ? (
            <EmptyState
              icon={<BellOff className="w-5 h-5" />}
              title={t('inc.silencesEmptyTitle')}
              description={t('inc.silencesEmptyDesc')}
              action={
                <Button
                  variant="primary"
                  size="md"
                  icon={<Plus className="w-3.5 h-3.5" />}
                  onClick={() => setShowCreateSilence(true)}
                >
                  {t('inc.addFirstSilence')}
                </Button>
              }
            />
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
                        className={`px-2 py-0.5 rounded-full text-[10.5px] font-mono tabular-nums whitespace-nowrap ${
                          active
                            ? 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)] border border-[var(--pg-warn-border)]'
                            : 'bg-[var(--pg-surface-elevated)] text-[var(--pg-text-muted)]'
                        }`}
                      >
                        {active
                          ? t('inc.silenceActiveLeft', { left: formatDurationSec(sil.ends_at - nowUnix) })
                          : statusLabel('expired')}
                      </span>
                      <span className="px-2 py-0.5 rounded-full bg-[var(--pg-surface-elevated)] text-[10.5px] font-mono text-[var(--pg-text-secondary)] whitespace-nowrap">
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
                  <div className="flex items-center gap-1.5 shrink-0">
                    {active ? (
                      <Button
                        variant="secondary"
                        size="sm"
                        onClick={() => setPendingConfirm({ kind: 'silence', id: sil.id, name: sil.name })}
                      >
                        {t('inc.endEarly')}
                      </Button>
                    ) : (
                      <IconButton
                        label={t('common.delete')}
                        variant="ghost"
                        size="sm"
                        dangerHover
                        icon={<Trash2 className="w-3.5 h-3.5" />}
                        onClick={() => setPendingConfirm({ kind: 'silence', id: sil.id, name: sil.name })}
                      />
                    )}
                  </div>
                </div>
              );
            })
          )}
        </section>
      )}

      {/* Create Silence Modal */}
      {showCreateSilence && (
        <Modal
          title={t('inc.newGlobalSilence')}
          subtitle={t('inc.silencesEmptyDesc')}
          onClose={() => setShowCreateSilence(false)}
          maxWidthClass="max-w-md"
          footerRight={
            <>
              <Button variant="ghost" size="md" onClick={() => setShowCreateSilence(false)}>
                {t('common.cancel')}
              </Button>
              <Button
                type="submit"
                form="pg-create-silence-form"
                variant="primary"
                size="md"
                loading={creatingSil}
              >
                {t('inc.createSilence')}
              </Button>
            </>
          }
        >
          <form id="pg-create-silence-form" onSubmit={handleCreateGlobalSilence} className="p-5 space-y-4">
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                {t('inc.newGlobalSilence')}
              </label>
              <input
                type="text"
                autoFocus
                placeholder={t('inc.silencePlaceholder')}
                value={newSilName}
                onChange={(e) => setNewSilName(e.target.value)}
                className="pg-input w-full h-9 rounded-[6px] px-3 text-xs"
              />
            </div>
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                {t('inc.duration')}
              </label>
              <select
                value={newSilDuration}
                onChange={(e) => setNewSilDuration(Number(e.target.value))}
                className="pg-input w-full h-9 rounded-[6px] px-3 text-xs"
              >
                <option value={60}>{t('inc.dur1h')}</option>
                <option value={240}>{t('inc.dur4h')}</option>
                <option value={1440}>{t('inc.dur24h')}</option>
                <option value={4320}>{t('inc.dur3d')}</option>
              </select>
            </div>
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                {t('inc.commentOptional')}
              </label>
              <input
                type="text"
                placeholder={t('inc.reasonPlaceholder')}
                value={newSilComment}
                onChange={(e) => setNewSilComment(e.target.value)}
                className="pg-input w-full h-9 rounded-[6px] px-3 text-xs"
              />
            </div>
          </form>
        </Modal>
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

      {pendingConfirm && (
        <ConfirmDialog
          title={t('common.deleteConfirmTitle', { name: pendingConfirm.name })}
          description={
            pendingConfirm.kind === 'rule'
              ? t('inc.deleteRuleConfirm', { name: pendingConfirm.name })
              : pendingConfirm.kind === 'channel'
                ? t('inc.deleteChannelConfirm', { name: pendingConfirm.name })
                : t('inc.deleteSilenceConfirm', { name: pendingConfirm.name })
          }
          loading={confirmBusy}
          onConfirm={executeConfirm}
          onCancel={() => setPendingConfirm(null)}
        />
      )}
    </div>
  );
}
