import { useMemo, useState } from 'react';
import {
  Activity,
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  Cpu,
  Plus,
  Router,
  Search,
  Sparkles,
  X,
  AlertCircle,
} from 'lucide-react';
import { api } from '../api/client';
import { useI18n } from '../i18n';
import type {
  DiscoveredPromMetric,
  PromAuthType,
  PromCustomMetricSpec,
  PromKind,
  TestScrapeResult,
} from '../types/monitor';
import { Button, Switch } from './ui';

export interface PromTargetFormState {
  scrapeUrl: string;
  promKind: PromKind;
  routerRole: '' | 'gateway' | 'ap' | 'generic';
  wanInterface: string;
  useDefaultProxy: boolean;
  proxyUrl: string;
  promAuthType: PromAuthType;
  promAuthToken: string;
  promAuthUser: string;
  promAuthPass: string;
  promInsecureTls: boolean;
  customMetrics: PromCustomMetricSpec[];
}

interface PromTargetConfigFieldsProps {
  hostId?: string;
  existingProxyDisplay?: string;
  hasExistingPromAuth?: boolean;
  state: PromTargetFormState;
  onChange: (patch: Partial<PromTargetFormState>) => void;
  onAutoName?: (suggestedName: string) => void;
}

const MAX_CUSTOM = 6;

export function PromTargetConfigFields({
  hostId,
  existingProxyDisplay,
  hasExistingPromAuth,
  state,
  onChange,
  onAutoName,
}: PromTargetConfigFieldsProps) {
  const { t } = useI18n();
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<TestScrapeResult | null>(null);
  const [advancedOpen, setAdvancedOpen] = useState(
    Boolean(
      state.useDefaultProxy ||
        state.proxyUrl ||
        existingProxyDisplay ||
        (state.promAuthType && state.promAuthType !== 'none') ||
        hasExistingPromAuth ||
        state.promInsecureTls,
    ),
  );
  const [metricQuery, setMetricQuery] = useState('');
  const [manualMetric, setManualMetric] = useState('');

  const handleTestScrape = async () => {
    if (!state.scrapeUrl.trim()) return;
    setTesting(true);
    setTestResult(null);
    try {
      const res = await api.testHostScrape({
        host_id: hostId,
        scrape_url: state.scrapeUrl.trim(),
        proxy_url: state.proxyUrl.trim() || undefined,
        use_default_proxy: state.useDefaultProxy,
        prom_auth_type: state.promAuthType || undefined,
        prom_auth_token: state.promAuthToken.trim() || undefined,
        prom_auth_user: state.promAuthUser.trim() || undefined,
        prom_auth_pass: state.promAuthPass || undefined,
        prom_insecure_tls: state.promInsecureTls,
        router_role: state.routerRole || undefined,
      });
      setTestResult(res);
      if (res.ok) {
        const patch: Partial<PromTargetFormState> = {};
        if (
          (state.promKind === '' || state.promKind === 'auto') &&
          (res.detected_prom_kind === 'node' ||
            res.detected_prom_kind === 'router' ||
            res.detected_prom_kind === 'app')
        ) {
          patch.promKind = res.detected_prom_kind;
        }
        if (
          res.detected_prom_kind === 'router' &&
          !state.routerRole &&
          (res.detected_role === 'gateway' || res.detected_role === 'ap')
        ) {
          patch.routerRole = res.detected_role;
        }
        if (Object.keys(patch).length > 0) {
          onChange(patch);
        }
        if (onAutoName && res.hostname) {
          onAutoName(res.hostname);
        }
      }
    } catch (err) {
      setTestResult({
        ok: false,
        latency_ms: 0,
        sample_count: 0,
        metric_count: 0,
        error: err instanceof Error ? err.message : 'Test scrape failed',
      });
    } finally {
      setTesting(false);
    }
  };

  const detectedKindLabel = (kind?: string) => {
    switch (kind) {
      case 'node':
        return t('addHost.promKindNode');
      case 'router':
        return t('addHost.promKindRouter');
      case 'app':
        return t('addHost.promKindApp');
      default:
        return t('addHost.promKindAuto');
    }
  };

  const selectedNames = useMemo(
    () => new Set(state.customMetrics.map((m) => m.metric)),
    [state.customMetrics],
  );

  const filteredDiscovered = useMemo(() => {
    const list = testResult?.metrics ?? [];
    const q = metricQuery.trim().toLowerCase();
    if (!q) return list.slice(0, 60);
    return list
      .filter(
        (m) =>
          m.name.toLowerCase().includes(q) ||
          (m.help && m.help.toLowerCase().includes(q)),
      )
      .slice(0, 60);
  }, [testResult, metricQuery]);

  const toggleDiscoveredMetric = (dm: DiscoveredPromMetric) => {
    if (selectedNames.has(dm.name)) {
      onChange({
        customMetrics: state.customMetrics.filter((m) => m.metric !== dm.name),
      });
      return;
    }
    if (state.customMetrics.length >= MAX_CUSTOM) return;
    const defaultUnit =
      dm.name.includes('_bytes')
        ? 'B'
        : dm.name.includes('_seconds')
          ? 's'
          : dm.suggested_kind === 'counter'
            ? '/s'
            : '';
    onChange({
      customMetrics: [
        ...state.customMetrics,
        {
          metric: dm.name,
          display_name: dm.name,
          unit: defaultUnit,
          kind: dm.suggested_kind,
        },
      ],
    });
  };

  const addManualMetric = () => {
    const trimmed = manualMetric.trim();
    if (!trimmed || selectedNames.has(trimmed) || state.customMetrics.length >= MAX_CUSTOM) return;
    onChange({
      customMetrics: [
        ...state.customMetrics,
        {
          metric: trimmed,
          display_name: trimmed,
          unit: trimmed.endsWith('_total') ? '/s' : '',
          kind: trimmed.endsWith('_total') ? 'counter' : 'gauge',
        },
      ],
    });
    setManualMetric('');
  };

  const updateCustomSpec = (idx: number, patch: Partial<PromCustomMetricSpec>) => {
    const next = state.customMetrics.map((item, i) => (i === idx ? { ...item, ...patch } : item));
    onChange({ customMetrics: next });
  };

  const removeCustomSpec = (idx: number) => {
    onChange({ customMetrics: state.customMetrics.filter((_, i) => i !== idx) });
  };

  const profiles: {
    id: PromKind;
    icon: React.ReactNode;
    title: string;
    desc: string;
  }[] = [
    {
      id: 'auto',
      icon: <Sparkles className="w-3.5 h-3.5" />,
      title: t('addHost.promKindAuto'),
      desc: t('addHost.promKindAutoDesc'),
    },
    {
      id: 'node',
      icon: <Cpu className="w-3.5 h-3.5" />,
      title: t('addHost.promKindNode'),
      desc: t('addHost.promKindNodeDesc'),
    },
    {
      id: 'router',
      icon: <Router className="w-3.5 h-3.5" />,
      title: t('addHost.promKindRouter'),
      desc: t('addHost.promKindRouterDesc'),
    },
    {
      id: 'app',
      icon: <Activity className="w-3.5 h-3.5" />,
      title: t('addHost.promKindApp'),
      desc: t('addHost.promKindAppDesc'),
    },
  ];

  const effectiveKind: PromKind = state.promKind || 'auto';

  return (
    <div className="space-y-4">
      {/* Scrape URL + Live Test & Auto-Detect */}
      <div>
        <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
          {t('addHost.scrapeUrl')}
        </label>
        <div className="flex items-center gap-2">
          <input
            type="url"
            required
            placeholder={t('addHost.scrapeUrlPlaceholder')}
            value={state.scrapeUrl}
            onChange={(e) => onChange({ scrapeUrl: e.target.value })}
            className="pg-input flex-1 min-w-0 rounded-[6px] px-3 py-2 text-sm font-mono"
          />
          <Button
            type="button"
            variant="secondary"
            size="md"
            loading={testing}
            disabled={!state.scrapeUrl.trim()}
            onClick={handleTestScrape}
            className="shrink-0 whitespace-nowrap"
          >
            {testing ? t('addHost.testingScrape') : t('addHost.testScrape')}
          </Button>
        </div>

        {testResult && (
          <div
            className={`mt-2 rounded-[6px] border px-3 py-2 text-xs flex items-start gap-2 ${
              testResult.ok
                ? 'bg-[var(--pg-ok-soft)] border-[var(--pg-ok-border)] text-[var(--pg-ok)]'
                : 'bg-[var(--pg-danger-soft)] border-[var(--pg-danger-border)] text-[var(--pg-danger)]'
            }`}
          >
            {testResult.ok ? (
              <CheckCircle2 className="w-3.5 h-3.5 shrink-0 mt-0.5" />
            ) : (
              <AlertCircle className="w-3.5 h-3.5 shrink-0 mt-0.5" />
            )}
            <span className="min-w-0 break-all">
              {testResult.ok
                ? t('addHost.testOkSummary', {
                    ms: testResult.latency_ms,
                    kind: detectedKindLabel(testResult.detected_prom_kind),
                    metrics: testResult.metric_count,
                  })
                : testResult.error}
            </span>
          </div>
        )}
      </div>

      {/* Target Profile Cards */}
      <div>
        <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
          {t('addHost.promKind')}
        </label>
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
          {profiles.map((p) => {
            const active = effectiveKind === p.id;
            return (
              <button
                key={p.id}
                type="button"
                onClick={() => onChange({ promKind: p.id })}
                className={`text-left rounded-[6px] border px-3 py-2.5 transition-colors duration-150 ${
                  active
                    ? 'border-[var(--pg-accent)] bg-[var(--pg-accent-soft)]'
                    : 'border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/40 hover:bg-[var(--pg-surface-hover)]'
                }`}
              >
                <div className="flex items-center gap-1.5 text-xs font-semibold text-[var(--pg-text)]">
                  <span className={active ? 'text-[var(--pg-accent)]' : 'text-[var(--pg-text-muted)]'}>
                    {p.icon}
                  </span>
                  <span className="truncate">{p.title}</span>
                </div>
                <div className="text-[11px] text-[var(--pg-text-secondary)] mt-0.5 leading-snug">
                  {p.desc}
                </div>
              </button>
            );
          })}
        </div>
      </div>

      {/* Router-specific fields (only shown for router profile) */}
      {effectiveKind === 'router' && (
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
          <div>
            <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
              {t('addHost.routerRole')}
            </label>
            <select
              value={state.routerRole}
              onChange={(e) =>
                onChange({ routerRole: e.target.value as '' | 'gateway' | 'ap' | 'generic' })
              }
              className="pg-input w-full rounded-[6px] px-3 py-2 text-sm"
            >
              <option value="">{t('addHost.roleAuto')}</option>
              <option value="gateway">{t('addHost.roleGateway')}</option>
              <option value="ap">{t('addHost.roleAP')}</option>
            </select>
          </div>
          <div>
            <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
              {t('addHost.wanIface')}
            </label>
            <input
              type="text"
              placeholder={t('addHost.wanIfacePlaceholder')}
              value={state.wanInterface}
              onChange={(e) => onChange({ wanInterface: e.target.value })}
              className="pg-input w-full rounded-[6px] px-3 py-2 text-sm font-mono"
            />
          </div>
        </div>
      )}

      {/* App / Custom Exporter metric picker */}
      {effectiveKind === 'app' && (
        <div className="rounded-[8px] border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/35 p-3.5 space-y-3">
          <div className="flex items-center justify-between gap-2">
            <div className="text-xs font-semibold text-[var(--pg-text)]">
              {t('addHost.customMetricsTitle', { max: MAX_CUSTOM })}
            </div>
            <span className="text-[11px] font-mono tabular-nums text-[var(--pg-text-secondary)]">
              {state.customMetrics.length} / {MAX_CUSTOM}
            </span>
          </div>
          <div className="text-[11px] text-[var(--pg-text-secondary)]">
            {t('addHost.customMetricsHint')}
          </div>

          {/* Selected custom metrics editor */}
          {state.customMetrics.length > 0 ? (
            <div className="space-y-2">
              {state.customMetrics.map((cm, idx) => (
                <div
                  key={`${cm.metric}-${idx}`}
                  className="rounded-[6px] border border-[var(--pg-border-subtle)] bg-[var(--pg-surface)] p-2 space-y-1.5"
                >
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[11px] font-mono text-[var(--pg-accent)] truncate">
                      {cm.metric}
                    </span>
                    <button
                      type="button"
                      onClick={() => removeCustomSpec(idx)}
                      className="text-[var(--pg-text-muted)] hover:text-[var(--pg-danger)] p-0.5 rounded"
                    >
                      <X className="w-3.5 h-3.5" />
                    </button>
                  </div>
                  <div className="grid grid-cols-12 gap-2">
                    <input
                      type="text"
                      value={cm.display_name ?? ''}
                      onChange={(e) => updateCustomSpec(idx, { display_name: e.target.value })}
                      placeholder={t('addHost.customMetricLabelPlaceholder')}
                      className="pg-input col-span-5 rounded-[6px] px-2 py-1 text-xs"
                    />
                    <input
                      type="text"
                      value={cm.unit ?? ''}
                      onChange={(e) => updateCustomSpec(idx, { unit: e.target.value })}
                      placeholder={t('addHost.customMetricUnitPlaceholder')}
                      className="pg-input col-span-3 rounded-[6px] px-2 py-1 text-xs font-mono"
                    />
                    <select
                      value={cm.kind ?? 'gauge'}
                      onChange={(e) =>
                        updateCustomSpec(idx, { kind: e.target.value as 'gauge' | 'counter' })
                      }
                      className="pg-input col-span-4 rounded-[6px] px-2 py-1 text-xs"
                    >
                      <option value="gauge">{t('addHost.customMetricGauge')}</option>
                      <option value="counter">{t('addHost.customMetricCounter')}</option>
                    </select>
                  </div>
                </div>
              ))}
            </div>
          ) : (
            <div className="text-[11px] text-[var(--pg-text-muted)] italic">
              {t('addHost.customMetricsEmpty')}
            </div>
          )}

          {/* Discovered metrics clickable picker (after Test Scrape) */}
          {testResult?.ok && (testResult.metrics?.length ?? 0) > 0 && (
            <div className="space-y-2 pt-1 border-t border-[var(--pg-border-subtle)]">
              <div className="relative">
                <Search className="w-3.5 h-3.5 text-[var(--pg-text-muted)] absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none" />
                <input
                  type="text"
                  value={metricQuery}
                  onChange={(e) => setMetricQuery(e.target.value)}
                  placeholder={t('addHost.customMetricsSearch')}
                  className="pg-input w-full rounded-[6px] pl-8 pr-2.5 py-1.5 text-xs"
                />
              </div>
              <div className="max-h-40 overflow-y-auto divide-y divide-[var(--pg-border-subtle)] rounded-[6px] border border-[var(--pg-border-subtle)] bg-[var(--pg-surface)]">
                {filteredDiscovered.map((dm) => {
                  const picked = selectedNames.has(dm.name);
                  const disabled = !picked && state.customMetrics.length >= MAX_CUSTOM;
                  return (
                    <button
                      key={dm.name}
                      type="button"
                      disabled={disabled}
                      onClick={() => toggleDiscoveredMetric(dm)}
                      className={`w-full text-left px-2.5 py-1.5 flex items-center justify-between gap-2 text-xs transition-colors ${
                        picked
                          ? 'bg-[var(--pg-accent-soft)] text-[var(--pg-accent)]'
                          : disabled
                            ? 'opacity-45 cursor-not-allowed'
                            : 'hover:bg-[var(--pg-surface-hover)] text-[var(--pg-text)]'
                      }`}
                    >
                      <div className="min-w-0">
                        <div className="font-mono text-[11px] truncate">{dm.name}</div>
                        {dm.help && (
                          <div className="text-[10px] text-[var(--pg-text-muted)] truncate">
                            {dm.help}
                          </div>
                        )}
                      </div>
                      <div className="flex items-center gap-2 shrink-0 font-mono text-[10px] tabular-nums text-[var(--pg-text-secondary)]">
                        <span>{Number.isInteger(dm.sample_value) ? dm.sample_value : dm.sample_value.toFixed(2)}</span>
                        <span className="px-1.5 py-0.5 rounded bg-[var(--pg-surface-elevated)]">
                          {dm.suggested_kind === 'counter' ? '/s' : 'G'}
                        </span>
                      </div>
                    </button>
                  );
                })}
              </div>
            </div>
          )}

          {/* Manual metric input */}
          {state.customMetrics.length < MAX_CUSTOM && (
            <div className="flex items-center gap-2">
              <input
                type="text"
                value={manualMetric}
                onChange={(e) => setManualMetric(e.target.value)}
                onKeyDown={(e) => {
                  if (e.key === 'Enter') {
                    e.preventDefault();
                    addManualMetric();
                  }
                }}
                placeholder={t('addHost.customMetricNamePlaceholder')}
                className="pg-input flex-1 min-w-0 rounded-[6px] px-2.5 py-1.5 text-xs font-mono"
              />
              <Button
                type="button"
                variant="secondary"
                size="sm"
                icon={<Plus className="w-3 h-3" />}
                disabled={!manualMetric.trim()}
                onClick={addManualMetric}
              >
                {t('addHost.customMetricsAddManual')}
              </Button>
            </div>
          )}
        </div>
      )}

      {/* Collapsible Advanced Connection (Proxy / Auth / TLS) */}
      <div className="rounded-[8px] border border-[var(--pg-border-subtle)] overflow-hidden">
        <button
          type="button"
          onClick={() => setAdvancedOpen((v) => !v)}
          className="w-full px-3.5 py-2.5 flex items-center justify-between text-xs font-medium text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)] transition-colors"
        >
          <span>{t('addHost.advancedConn')}</span>
          {advancedOpen ? (
            <ChevronDown className="w-3.5 h-3.5" />
          ) : (
            <ChevronRight className="w-3.5 h-3.5" />
          )}
        </button>

        {advancedOpen && (
          <div className="px-3.5 pb-3.5 pt-2 space-y-3 border-t border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/25">
            {/* Proxy */}
            <div className="flex items-center justify-between gap-3">
              <div className="min-w-0">
                <div className="text-xs font-medium text-[var(--pg-text)]">
                  {t('addHost.useDefaultProxy')}
                </div>
                <div className="text-[11px] text-[var(--pg-text-muted)]">
                  {t('addHost.useDefaultProxyHint')}
                </div>
              </div>
              <Switch
                checked={state.useDefaultProxy}
                onChange={(checked) => onChange({ useDefaultProxy: checked })}
                label={t('addHost.useDefaultProxy')}
              />
            </div>

            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                {t('addHost.proxyUrl')}
              </label>
              <input
                type="text"
                value={state.proxyUrl}
                onChange={(e) => onChange({ proxyUrl: e.target.value })}
                placeholder={t('addHost.proxyUrlPlaceholder')}
                className="pg-input w-full rounded-[6px] px-3 py-1.5 text-xs font-mono"
              />
              {existingProxyDisplay && !state.proxyUrl && (
                <div className="text-[11px] text-[var(--pg-text-muted)] mt-1 font-mono">
                  {t('addHost.proxyKeepHint', { display: existingProxyDisplay })}
                </div>
              )}
            </div>

            {/* HTTP Auth */}
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div>
                <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                  {t('addHost.authType')}
                </label>
                <select
                  value={state.promAuthType || 'none'}
                  onChange={(e) =>
                    onChange({
                      promAuthType: e.target.value as PromAuthType,
                    })
                  }
                  className="pg-input w-full rounded-[6px] px-3 py-1.5 text-xs"
                >
                  <option value="none">{t('addHost.authNone')}</option>
                  <option value="bearer">{t('addHost.authBearer')}</option>
                  <option value="basic">{t('addHost.authBasic')}</option>
                </select>
              </div>

              {state.promAuthType === 'bearer' && (
                <div>
                  <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                    {t('addHost.authToken')}
                  </label>
                  <input
                    type="password"
                    value={state.promAuthToken}
                    onChange={(e) => onChange({ promAuthToken: e.target.value })}
                    placeholder={
                      hasExistingPromAuth
                        ? '••••••••'
                        : t('addHost.authTokenPlaceholder')
                    }
                    className="pg-input w-full rounded-[6px] px-3 py-1.5 text-xs font-mono"
                  />
                </div>
              )}
            </div>

            {state.promAuthType === 'basic' && (
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div>
                  <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                    {t('addHost.authUser')}
                  </label>
                  <input
                    type="text"
                    value={state.promAuthUser}
                    onChange={(e) => onChange({ promAuthUser: e.target.value })}
                    className="pg-input w-full rounded-[6px] px-3 py-1.5 text-xs font-mono"
                  />
                </div>
                <div>
                  <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                    {t('addHost.authPass')}
                  </label>
                  <input
                    type="password"
                    value={state.promAuthPass}
                    onChange={(e) => onChange({ promAuthPass: e.target.value })}
                    placeholder={hasExistingPromAuth ? '••••••••' : ''}
                    className="pg-input w-full rounded-[6px] px-3 py-1.5 text-xs font-mono"
                  />
                </div>
              </div>
            )}

            {hasExistingPromAuth &&
              (state.promAuthType === 'bearer' || state.promAuthType === 'basic') && (
                <div className="text-[11px] text-[var(--pg-text-muted)]">
                  {t('addHost.authKeepHint')}
                </div>
              )}

            {/* Insecure TLS */}
            <div className="flex items-center justify-between gap-3 pt-1">
              <span className="text-xs text-[var(--pg-text-secondary)]">
                {t('addHost.insecureTls')}
              </span>
              <Switch
                checked={state.promInsecureTls}
                onChange={(checked) => onChange({ promInsecureTls: checked })}
                label={t('addHost.insecureTls')}
              />
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
