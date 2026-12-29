import React, { useState } from 'react';
import { AlertCircle, Check, CheckCircle2, Copy, Download, Server, Terminal } from 'lucide-react';
import { api } from '../api/client';
import { useI18n } from '../i18n';
import type { CreateHostResponse, PromKind, TestPullResult } from '../types/monitor';
import { PromTargetConfigFields, type PromTargetFormState } from './PromTargetConfigFields';
import { Button, Modal, Segmented, Switch } from './ui';

type OnboardingMode = 'agent' | 'agent_pull' | 'prometheus';

interface AddHostModalProps {
  defaultMode?: OnboardingMode;
  defaultPromKind?: PromKind;
  onClose: () => void;
  onCreated: () => void;
}

export function AddHostModal({
  defaultMode = 'agent',
  defaultPromKind,
  onClose,
  onCreated,
}: AddHostModalProps) {
  const { t } = useI18n();
  const [sourceType, setSourceType] = useState<OnboardingMode>(defaultMode);
  const [name, setName] = useState('');
  const [tagsRaw, setTagsRaw] = useState('');
  const [intervalSec, setIntervalSec] = useState(defaultMode === 'prometheus' ? 30 : 15);
  const [dockerEnabled, setDockerEnabled] = useState(true);

  // Passive agent_pull state
  const [pullUrl, setPullUrl] = useState('');
  const [pullUseDefaultProxy, setPullUseDefaultProxy] = useState(false);
  const [pullProxyUrl, setPullProxyUrl] = useState('');

  // Prometheus state
  const [prom, setProm] = useState<PromTargetFormState>({
    scrapeUrl: '',
    promKind: defaultPromKind ?? (defaultMode === 'prometheus' ? 'router' : 'auto'),
    routerRole: '',
    wanInterface: '',
    useDefaultProxy: false,
    proxyUrl: '',
    promAuthType: 'none',
    promAuthToken: '',
    promAuthUser: '',
    promAuthPass: '',
    promInsecureTls: false,
    customMetrics: [],
  });

  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');
  const [result, setResult] = useState<CreateHostResponse | null>(null);
  const [resultMode, setResultMode] = useState<OnboardingMode>('agent');
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const [activeTab, setActiveTab] = useState<'systemd' | 'binary' | 'windows'>('systemd');

  // Post-create connectivity test for agent_pull
  const [testingPull, setTestingPull] = useState(false);
  const [pullTestRes, setPullTestRes] = useState<TestPullResult | null>(null);

  const handleModeChange = (next: OnboardingMode) => {
    setSourceType(next);
    setError('');
    setIntervalSec(next === 'prometheus' ? 30 : 15);
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setSubmitting(true);
    try {
      const tags = tagsRaw
        .split(',')
        .map((tag) => tag.trim())
        .filter(Boolean);

      const res = await api.createHost({
        name: name.trim(),
        tags,
        interval_sec: intervalSec,
        docker_enabled: sourceType === 'prometheus' ? false : dockerEnabled,
        source_type: sourceType,
        ...(sourceType === 'agent_pull'
          ? {
              pull_url: pullUrl.trim(),
              use_default_proxy: pullUseDefaultProxy,
              proxy_url: pullProxyUrl.trim() || undefined,
            }
          : {}),
        ...(sourceType === 'prometheus'
          ? {
              scrape_url: prom.scrapeUrl.trim(),
              prom_kind: prom.promKind || 'auto',
              router_role: prom.promKind === 'router' ? prom.routerRole : '',
              wan_interface: prom.promKind === 'router' ? prom.wanInterface.trim() : '',
              use_default_proxy: prom.useDefaultProxy,
              proxy_url: prom.proxyUrl.trim() || undefined,
              prom_auth_type: prom.promAuthType || 'none',
              prom_auth_token:
                prom.promAuthType === 'bearer' ? prom.promAuthToken.trim() : undefined,
              prom_auth_user:
                prom.promAuthType === 'basic' ? prom.promAuthUser.trim() : undefined,
              prom_auth_pass: prom.promAuthType === 'basic' ? prom.promAuthPass : undefined,
              prom_insecure_tls: prom.promInsecureTls,
              custom_metrics: prom.promKind === 'app' ? prom.customMetrics : undefined,
            }
          : {}),
      });
      onCreated();
      if (sourceType === 'prometheus') {
        onClose();
        return;
      }
      setResultMode(sourceType);
      setResult(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to create host');
    } finally {
      setSubmitting(false);
    }
  };

  const handleTestPullAfterCreate = async () => {
    if (!result) return;
    setTestingPull(true);
    setPullTestRes(null);
    try {
      const res = await api.testHostPull({
        host_id: result.host.id,
        pull_url: pullUrl.trim(),
        token: result.token,
        proxy_url: pullProxyUrl.trim() || undefined,
        use_default_proxy: pullUseDefaultProxy,
      });
      setPullTestRes(res);
    } catch (err) {
      setPullTestRes({
        ok: false,
        latency_ms: 0,
        error: err instanceof Error ? err.message : 'Test pull failed',
      });
    } finally {
      setTestingPull(false);
    }
  };

  const copyText = async (key: string, text: string) => {
    try {
      await navigator.clipboard.writeText(text);
      setCopiedKey(key);
      setTimeout(() => setCopiedKey(null), 1800);
    } catch {
      const ta = document.createElement('textarea');
      ta.value = text;
      document.body.appendChild(ta);
      ta.select();
      document.execCommand('copy');
      document.body.removeChild(ta);
      setCopiedKey(key);
      setTimeout(() => setCopiedKey(null), 1800);
    }
  };

  const activeCmd = result
    ? resultMode === 'agent_pull'
      ? result.pull_command || ''
      : activeTab === 'systemd'
        ? result.install_command
        : activeTab === 'binary'
          ? result.binary_command
          : result.powershell_command
    : '';

  const formInvalid =
    !name.trim() ||
    (sourceType === 'prometheus' && !prom.scrapeUrl.trim()) ||
    (sourceType === 'agent_pull' && !pullUrl.trim());

  const subtitle = result
    ? resultMode === 'agent_pull'
      ? t('addHost.subDeployPull')
      : t('addHost.subDeploy')
    : sourceType === 'prometheus'
      ? t('addHost.subProm')
      : sourceType === 'agent_pull'
        ? t('addHost.subAgentPull')
        : t('addHost.subCreate');

  const submitLabel = submitting
    ? t('common.creating')
    : sourceType === 'prometheus'
      ? t('addHost.submitProm')
      : sourceType === 'agent_pull'
        ? t('addHost.submitPull')
        : t('addHost.submit');

  return (
    <Modal
      maxWidthClass={sourceType === 'prometheus' ? 'max-w-2xl' : 'max-w-xl'}
      onClose={onClose}
      icon={
        <div className="w-8 h-8 rounded-[6px] bg-[var(--pg-accent-soft)] border border-[var(--pg-accent-border)] text-[var(--pg-accent)] flex items-center justify-center">
          <Server className="w-4 h-4" />
        </div>
      }
      title={result ? t('addHost.titleDeploy') : t('addHost.titleCreate')}
      subtitle={subtitle}
      footerRight={
        !result ? (
          <>
            <Button variant="ghost" size="md" onClick={onClose}>
              {t('common.cancel')}
            </Button>
            <Button
              type="submit"
              form="add-host-form"
              variant="primary"
              size="md"
              loading={submitting}
              disabled={formInvalid}
            >
              {submitLabel}
            </Button>
          </>
        ) : (
          <Button variant="primary" size="md" onClick={onClose}>
            {t('common.done')}
          </Button>
        )
      }
    >
      {!result ? (
        <form id="add-host-form" onSubmit={handleSubmit} className="p-5 space-y-4">
          <Segmented
            fullWidth
            size="md"
            value={sourceType}
            onChange={handleModeChange}
            options={[
              { value: 'agent', label: t('addHost.modeAgent') },
              { value: 'agent_pull', label: t('addHost.modeAgentPull') },
              { value: 'prometheus', label: t('addHost.modeProm') },
            ]}
          />

          {error && (
            <div className="rounded-[6px] bg-[var(--pg-danger-soft)] border border-[var(--pg-danger-border)] px-3.5 py-2.5 text-xs text-[var(--pg-danger)]">
              {error}
            </div>
          )}

          <div>
            <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
              {t('addHost.name')}
            </label>
            <input
              type="text"
              required
              maxLength={80}
              placeholder={t('addHost.namePlaceholder')}
              value={name}
              onChange={(e) => setName(e.target.value)}
              className="pg-input w-full rounded-[6px] px-3 py-2 text-sm"
              autoFocus
            />
          </div>

          {sourceType === 'prometheus' && (
            <PromTargetConfigFields
              state={prom}
              onChange={(patch) => setProm((prev) => ({ ...prev, ...patch }))}
              onAutoName={(suggested) => {
                if (!name.trim()) setName(suggested);
              }}
            />
          )}

          {sourceType === 'agent_pull' && (
            <div className="space-y-3.5">
              <div>
                <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                  {t('addHost.pullUrl')}
                </label>
                <input
                  type="url"
                  required
                  placeholder={t('addHost.pullUrlPlaceholder')}
                  value={pullUrl}
                  onChange={(e) => setPullUrl(e.target.value)}
                  className="pg-input w-full rounded-[6px] px-3 py-2 text-sm font-mono"
                />
              </div>

              <div className="rounded-[8px] border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/30 p-3.5 space-y-3">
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
                    checked={pullUseDefaultProxy}
                    onChange={setPullUseDefaultProxy}
                    label={t('addHost.useDefaultProxy')}
                  />
                </div>
                <div>
                  <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                    {t('addHost.proxyUrl')}
                  </label>
                  <input
                    type="text"
                    value={pullProxyUrl}
                    onChange={(e) => setPullProxyUrl(e.target.value)}
                    placeholder={t('addHost.proxyUrlPlaceholder')}
                    className="pg-input w-full rounded-[6px] px-3 py-1.5 text-xs font-mono"
                  />
                </div>
              </div>
            </div>
          )}

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                {t('addHost.tags')}
              </label>
              <input
                type="text"
                placeholder={t('addHost.tagsPlaceholder')}
                value={tagsRaw}
                onChange={(e) => setTagsRaw(e.target.value)}
                className="pg-input w-full rounded-[6px] px-3 py-2 text-sm"
              />
            </div>
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                {t('addHost.interval')}
              </label>
              <select
                value={intervalSec}
                onChange={(e) => setIntervalSec(Number(e.target.value))}
                className="pg-input w-full rounded-[6px] px-3 py-2 text-sm"
              >
                <option value={5}>{t('addHost.interval5')}</option>
                <option value={10}>{t('addHost.interval10')}</option>
                <option value={15}>{t('addHost.interval15')}</option>
                <option value={30}>{t('addHost.interval30')}</option>
                <option value={60}>{t('addHost.interval60')}</option>
              </select>
            </div>
          </div>

          {(sourceType === 'agent' || sourceType === 'agent_pull') && (
            <div className="flex items-center justify-between gap-3 rounded-[8px] border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/40 px-3.5 py-2.5">
              <div>
                <div className="text-xs font-medium text-[var(--pg-text)]">{t('addHost.docker')}</div>
                <div className="text-[11px] text-[var(--pg-text-secondary)]">{t('addHost.dockerDesc')}</div>
              </div>
              <Switch
                checked={dockerEnabled}
                onChange={setDockerEnabled}
                label={t('addHost.docker')}
              />
            </div>
          )}
        </form>
      ) : (
        <div className="p-5 space-y-4">
          <div className="rounded-[8px] bg-[var(--pg-warn-soft)] border border-[var(--pg-warn-border)] px-3.5 py-2.5 text-xs text-[var(--pg-warn)]">
            {t('addHost.tokenWarn')}
          </div>

          {resultMode === 'agent' ? (
            <Segmented
              size="sm"
              value={activeTab}
              onChange={setActiveTab}
              options={[
                { value: 'systemd', label: t('addHost.tabSystemd') },
                { value: 'binary', label: t('addHost.tabBinary') },
                { value: 'windows', label: t('addHost.tabWindows') },
              ]}
            />
          ) : (
            <div className="text-xs text-[var(--pg-text-secondary)]">
              {t('addHost.pullCmdHint')}
            </div>
          )}

          <div className="rounded-[8px] border border-[var(--pg-border-subtle)] bg-[var(--pg-canvas)] p-3.5">
            <div className="flex items-center justify-between mb-2 gap-2 flex-wrap">
              <span className="flex items-center gap-1.5 text-[11px] font-medium text-[var(--pg-text-secondary)]">
                <Terminal className="w-3.5 h-3.5" /> {t('addHost.command')}
              </span>
              <div className="flex items-center gap-3">
                {resultMode === 'agent' && activeTab === 'windows' && (
                  <a
                    href="/downloads/pulsegrid-agent-windows-amd64.exe"
                    download="pulsegrid-agent-windows-amd64.exe"
                    className="flex items-center gap-1 text-xs font-medium text-[var(--pg-accent)] hover:text-[var(--pg-accent-hover)] whitespace-nowrap"
                  >
                    <Download className="w-3.5 h-3.5" />
                    {t('addHost.downloadExe')}
                  </a>
                )}
                {resultMode === 'agent_pull' && (
                  <>
                    <a
                      href="/downloads/pulsegrid-agent-linux-amd64"
                      download="pulsegrid-agent-linux-amd64"
                      className="flex items-center gap-1 text-xs font-medium text-[var(--pg-accent)] hover:text-[var(--pg-accent-hover)] whitespace-nowrap"
                    >
                      <Download className="w-3.5 h-3.5" />
                      {t('addHost.downloadLinuxAmd64')}
                    </a>
                    <a
                      href="/downloads/pulsegrid-agent-linux-arm64"
                      download="pulsegrid-agent-linux-arm64"
                      className="flex items-center gap-1 text-xs font-medium text-[var(--pg-accent)] hover:text-[var(--pg-accent-hover)] whitespace-nowrap"
                    >
                      <Download className="w-3.5 h-3.5" />
                      {t('addHost.downloadLinuxArm64')}
                    </a>
                  </>
                )}
                <button
                  type="button"
                  onClick={() => copyText('cmd', activeCmd)}
                  className="flex items-center gap-1 text-xs font-medium text-[var(--pg-accent)] hover:text-[var(--pg-accent-hover)] whitespace-nowrap"
                >
                  {copiedKey === 'cmd' ? <Check className="w-3.5 h-3.5" /> : <Copy className="w-3.5 h-3.5" />}
                  {copiedKey === 'cmd' ? t('common.copied') : t('common.copy')}
                </button>
              </div>
            </div>
            <pre className="text-xs font-mono text-[var(--pg-text)] whitespace-pre-wrap break-all leading-relaxed">
              {activeCmd}
            </pre>
          </div>

          {resultMode === 'agent_pull' && (
            <div className="space-y-2">
              <div className="flex items-center justify-end">
                <Button
                  type="button"
                  variant="secondary"
                  size="sm"
                  loading={testingPull}
                  onClick={handleTestPullAfterCreate}
                >
                  {testingPull ? t('addHost.testingPull') : t('addHost.testPull')}
                </Button>
              </div>
              {pullTestRes && (
                <div
                  className={`rounded-[6px] border px-3 py-2 text-xs flex items-start gap-2 ${
                    pullTestRes.ok
                      ? 'bg-[var(--pg-ok-soft)] border-[var(--pg-ok-border)] text-[var(--pg-ok)]'
                      : 'bg-[var(--pg-danger-soft)] border-[var(--pg-danger-border)] text-[var(--pg-danger)]'
                  }`}
                >
                  {pullTestRes.ok ? (
                    <CheckCircle2 className="w-3.5 h-3.5 shrink-0 mt-0.5" />
                  ) : (
                    <AlertCircle className="w-3.5 h-3.5 shrink-0 mt-0.5" />
                  )}
                  <span className="break-all">
                    {pullTestRes.ok
                      ? t('addHost.testPullOk', {
                          ms: pullTestRes.latency_ms,
                          host: pullTestRes.hostname || result.host.name,
                          os: pullTestRes.os || 'linux',
                          arch: pullTestRes.arch || 'amd64',
                        })
                      : pullTestRes.error}
                  </span>
                </div>
              )}
            </div>
          )}

          <div className="rounded-[8px] border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/40 px-3.5 py-2.5 flex items-center justify-between gap-3">
            <div className="min-w-0">
              <div className="text-[11px] text-[var(--pg-text-secondary)]">{t('addHost.hostToken')}</div>
              <div className="text-xs font-mono text-[var(--pg-text)] truncate">{result.token}</div>
            </div>
            <Button
              variant="secondary"
              size="sm"
              onClick={() => copyText('tok', result.token)}
              icon={
                copiedKey === 'tok' ? (
                  <Check className="w-3.5 h-3.5 text-[var(--pg-ok)]" />
                ) : (
                  <Copy className="w-3.5 h-3.5" />
                )
              }
            >
              {copiedKey === 'tok' ? t('common.copied') : t('addHost.copyToken')}
            </Button>
          </div>
        </div>
      )}
    </Modal>
  );
}
