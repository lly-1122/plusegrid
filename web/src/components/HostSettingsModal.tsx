import React, { useState } from 'react';
import { AlertCircle, Check, CheckCircle2, Copy, KeyRound, Trash2 } from 'lucide-react';
import { api } from '../api/client';
import { useI18n } from '../i18n';
import type { HostOverview, TestPullResult } from '../types/monitor';
import { getEffectivePromKind } from '../utils/hostKind';
import { PromTargetConfigFields, type PromTargetFormState } from './PromTargetConfigFields';
import { Button, ConfirmDialog, Modal, Switch } from './ui';

interface HostSettingsModalProps {
  host: HostOverview;
  onClose: () => void;
  onUpdated: () => void;
  onDeleted: () => void;
}

export function HostSettingsModal({
  host,
  onClose,
  onUpdated,
  onDeleted,
}: HostSettingsModalProps) {
  const { t } = useI18n();
  const isProm = host.config.source_type === 'prometheus';
  const isPull = host.config.source_type === 'agent_pull';

  const [name, setName] = useState(host.name);
  const [tagsRaw, setTagsRaw] = useState(host.tags.join(', '));
  const [intervalSec, setIntervalSec] = useState(host.config.interval_sec || (isProm ? 30 : 15));
  const [dockerEnabled, setDockerEnabled] = useState(host.config.docker_enabled);

  // Passive agent_pull state
  const [pullUrl, setPullUrl] = useState(host.config.pull_url ?? '');
  const [pullUseDefaultProxy, setPullUseDefaultProxy] = useState(
    Boolean(host.config.use_default_proxy),
  );
  const [pullProxyUrl, setPullProxyUrl] = useState('');
  const [testingPull, setTestingPull] = useState(false);
  const [pullTestRes, setPullTestRes] = useState<TestPullResult | null>(null);

  // Prometheus state
  const [prom, setProm] = useState<PromTargetFormState>({
    scrapeUrl: host.config.scrape_url ?? '',
    promKind: isProm ? getEffectivePromKind(host) || 'router' : 'auto',
    routerRole: host.config.router_role ?? '',
    wanInterface: host.config.wan_interface ?? '',
    useDefaultProxy: Boolean(host.config.use_default_proxy),
    proxyUrl: '',
    promAuthType: host.config.prom_auth_type || 'none',
    promAuthToken: '',
    promAuthUser: host.config.prom_auth_user ?? '',
    promAuthPass: '',
    promInsecureTls: Boolean(host.config.prom_insecure_tls),
    customMetrics: host.config.custom_metrics ?? [],
  });

  const [saving, setSaving] = useState(false);
  const [rotating, setRotating] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [error, setError] = useState('');
  const [rotatedCmd, setRotatedCmd] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setSaving(true);
    try {
      const tags = tagsRaw
        .split(',')
        .map((tag) => tag.trim())
        .filter(Boolean);

      await api.updateHost(host.id, {
        name: name.trim(),
        tags,
        interval_sec: intervalSec,
        docker_enabled: isProm ? false : dockerEnabled,
        ...(isPull
          ? {
              source_type: 'agent_pull',
              pull_url: pullUrl.trim(),
              use_default_proxy: pullUseDefaultProxy,
              // Omit blank proxy_url if existing proxy was configured so backend keeps stored credentials
              ...(pullProxyUrl.trim() ? { proxy_url: pullProxyUrl.trim() } : {}),
            }
          : {}),
        ...(isProm
          ? {
              source_type: 'prometheus',
              scrape_url: prom.scrapeUrl.trim(),
              prom_kind: prom.promKind || 'auto',
              router_role: prom.promKind === 'router' ? prom.routerRole : '',
              wan_interface: prom.promKind === 'router' ? prom.wanInterface.trim() : '',
              use_default_proxy: prom.useDefaultProxy,
              ...(prom.proxyUrl.trim() ? { proxy_url: prom.proxyUrl.trim() } : {}),
              prom_auth_type: prom.promAuthType || 'none',
              // Omit unchanged secrets on PATCH so stored credentials are never overwritten
              ...(prom.promAuthType === 'bearer' && prom.promAuthToken.trim()
                ? { prom_auth_token: prom.promAuthToken.trim() }
                : {}),
              ...(prom.promAuthType === 'basic'
                ? {
                    prom_auth_user: prom.promAuthUser.trim(),
                    ...(prom.promAuthPass ? { prom_auth_pass: prom.promAuthPass } : {}),
                  }
                : {}),
              prom_insecure_tls: prom.promInsecureTls,
              custom_metrics: prom.promKind === 'app' ? prom.customMetrics : [],
            }
          : {}),
      });
      onUpdated();
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Update failed');
    } finally {
      setSaving(false);
    }
  };

  const handleTestPull = async () => {
    setTestingPull(true);
    setPullTestRes(null);
    try {
      const res = await api.testHostPull({
        host_id: host.id,
        pull_url: pullUrl.trim(),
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

  const handleRotate = async () => {
    setError('');
    setRotating(true);
    try {
      const res = await api.rotateHostToken(host.id);
      if (isPull && res.pull_command) {
        setRotatedCmd(res.pull_command);
      } else {
        setRotatedCmd(host.os === 'windows' ? res.powershell_command : res.install_command);
      }
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to rotate token');
    } finally {
      setRotating(false);
    }
  };

  const handleDelete = async () => {
    setError('');
    setDeleting(true);
    try {
      await api.deleteHost(host.id);
      onDeleted();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Delete failed');
      setDeleting(false);
      setConfirmDelete(false);
    }
  };

  return (
    <>
      <Modal
        maxWidthClass={isProm ? 'max-w-2xl' : 'max-w-lg'}
        onClose={onClose}
        disableEscape={confirmDelete}
        title={isProm ? t('hostSettings.deviceTitle') : t('hostSettings.title')}
        subtitle={
          isProm
            ? t('hostSettings.deviceSubtitle')
            : isPull
              ? t('hostSettings.pullSubtitle')
              : t('hostSettings.subtitle')
        }
        footerLeft={
          <Button
            variant="ghost"
            size="md"
            icon={<Trash2 className="w-3.5 h-3.5" />}
            onClick={() => setConfirmDelete(true)}
            className="text-[var(--pg-danger)] hover:text-[var(--pg-danger)] hover:bg-[var(--pg-danger-soft)]"
          >
            {t('hostSettings.deleteHost')}
          </Button>
        }
        footerRight={
          <>
            <Button variant="ghost" size="md" onClick={onClose}>
              {t('common.cancel')}
            </Button>
            <Button
              type="submit"
              form="host-settings-form"
              variant="primary"
              size="md"
              loading={saving}
            >
              {saving ? t('common.saving') : t('common.saveChanges')}
            </Button>
          </>
        }
      >
        <form id="host-settings-form" onSubmit={handleSave} className="p-5 space-y-4">
          {error && (
            <div className="rounded-[6px] bg-[var(--pg-danger-soft)] border border-[var(--pg-danger-border)] px-3.5 py-2 text-xs text-[var(--pg-danger)]">
              {error}
            </div>
          )}

          <div>
            <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
              {t('hostSettings.name')}
            </label>
            <input
              type="text"
              required
              value={name}
              onChange={(e) => setName(e.target.value)}
              className="pg-input w-full rounded-[6px] px-3 py-2 text-sm"
            />
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                {t('hostSettings.tags')}
              </label>
              <input
                type="text"
                value={tagsRaw}
                onChange={(e) => setTagsRaw(e.target.value)}
                className="pg-input w-full rounded-[6px] px-3 py-2 text-sm"
              />
            </div>
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                {t('hostSettings.interval')}
              </label>
              <select
                value={intervalSec}
                onChange={(e) => setIntervalSec(Number(e.target.value))}
                className="pg-input w-full rounded-[6px] px-3 py-2 text-sm"
              >
                <option value={5}>5s</option>
                <option value={10}>10s</option>
                <option value={15}>15s</option>
                <option value={30}>30s</option>
                <option value={60}>60s</option>
              </select>
            </div>
          </div>

          {isProm ? (
            <PromTargetConfigFields
              hostId={host.id}
              existingProxyDisplay={host.config.proxy_display}
              hasExistingPromAuth={host.config.has_prom_auth}
              state={prom}
              onChange={(patch) => setProm((prev) => ({ ...prev, ...patch }))}
            />
          ) : (
            <>
              {isPull && (
                <div className="space-y-3">
                  <div>
                    <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                      {t('addHost.pullUrl')}
                    </label>
                    <div className="flex items-center gap-2">
                      <input
                        type="url"
                        required
                        value={pullUrl}
                        onChange={(e) => setPullUrl(e.target.value)}
                        className="pg-input flex-1 min-w-0 rounded-[6px] px-3 py-2 text-sm font-mono"
                      />
                      <Button
                        type="button"
                        variant="secondary"
                        size="md"
                        loading={testingPull}
                        disabled={!pullUrl.trim()}
                        onClick={handleTestPull}
                        className="shrink-0 whitespace-nowrap"
                      >
                        {testingPull ? t('addHost.testingPull') : t('addHost.testPull')}
                      </Button>
                    </div>
                    {pullTestRes && (
                      <div
                        className={`mt-2 rounded-[6px] border px-3 py-2 text-xs flex items-start gap-2 ${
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
                                host: pullTestRes.hostname || host.name,
                                os: pullTestRes.os || host.os || 'linux',
                                arch: pullTestRes.arch || host.arch || 'amd64',
                              })
                            : pullTestRes.error}
                        </span>
                      </div>
                    )}
                  </div>

                  <div className="rounded-[8px] border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/30 p-3 space-y-2.5">
                    <div className="flex items-center justify-between gap-3">
                      <span className="text-xs font-medium text-[var(--pg-text)]">
                        {t('addHost.useDefaultProxy')}
                      </span>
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
                      {host.config.proxy_display && !pullProxyUrl && (
                        <div className="text-[11px] text-[var(--pg-text-muted)] mt-1 font-mono">
                          {t('addHost.proxyKeepHint', { display: host.config.proxy_display })}
                        </div>
                      )}
                    </div>
                  </div>
                </div>
              )}

              <div className="flex items-center justify-between gap-3 rounded-[8px] border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/40 px-3.5 py-2.5">
                <span className="text-xs font-medium text-[var(--pg-text)]">
                  {t('hostSettings.enableDocker')}
                </span>
                <Switch
                  checked={dockerEnabled}
                  onChange={setDockerEnabled}
                  label={t('hostSettings.enableDocker')}
                />
              </div>

              {/* Token rotation */}
              <div className="rounded-[8px] border border-[var(--pg-border-subtle)] p-3.5 space-y-2.5">
                <div className="flex items-center justify-between gap-3">
                  <div className="min-w-0">
                    <div className="text-xs font-medium text-[var(--pg-text)]">
                      {t('hostSettings.agentToken')}
                    </div>
                    <div className="text-[11px] text-[var(--pg-text-secondary)]">
                      {t('hostSettings.rotateDesc')}
                    </div>
                  </div>
                  <Button
                    variant="secondary"
                    size="md"
                    loading={rotating}
                    icon={<KeyRound className="w-3.5 h-3.5" />}
                    onClick={handleRotate}
                  >
                    {rotating ? t('hostSettings.rotating') : t('hostSettings.rotate')}
                  </Button>
                </div>
                {rotatedCmd && (
                  <div className="rounded-[6px] bg-[var(--pg-canvas)] border border-[var(--pg-border-subtle)] p-2.5 space-y-1.5">
                    <div className="flex items-center justify-between">
                      <span className="text-[11px] text-[var(--pg-warn)]">{t('hostSettings.newCmd')}</span>
                      <button
                        type="button"
                        onClick={() => {
                          navigator.clipboard?.writeText(rotatedCmd);
                          setCopied(true);
                          setTimeout(() => setCopied(false), 1500);
                        }}
                        className="text-[11px] text-[var(--pg-info)] flex items-center gap-1 whitespace-nowrap"
                      >
                        {copied ? <Check className="w-3 h-3" /> : <Copy className="w-3 h-3" />}
                        {copied ? t('common.copied') : t('common.copy')}
                      </button>
                    </div>
                    <pre className="text-[11px] font-mono text-[var(--pg-text)] break-all whitespace-pre-wrap">
                      {rotatedCmd}
                    </pre>
                  </div>
                )}
              </div>
            </>
          )}
        </form>
      </Modal>

      {confirmDelete && (
        <ConfirmDialog
          title={t('hostSettings.deleteHost')}
          description={`${host.name} — ${t('hostSettings.deleteConfirm')}`}
          confirmLabel={deleting ? t('common.deleting') : t('common.confirmDelete')}
          loading={deleting}
          onConfirm={handleDelete}
          onCancel={() => setConfirmDelete(false)}
        />
      )}
    </>
  );
}
