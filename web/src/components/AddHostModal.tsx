import React, { useState } from 'react';
import { Check, Copy, Download, Server, Terminal, X } from 'lucide-react';
import { api } from '../api/client';
import { useI18n } from '../i18n';
import type { CreateHostResponse } from '../types/monitor';

interface AddHostModalProps {
  defaultMode?: 'agent' | 'prometheus';
  onClose: () => void;
  onCreated: () => void;
}

export function AddHostModal({ defaultMode = 'agent', onClose, onCreated }: AddHostModalProps) {
  const { t } = useI18n();
  const [sourceType, setSourceType] = useState<'agent' | 'prometheus'>(defaultMode);
  const [name, setName] = useState('');
  const [tagsRaw, setTagsRaw] = useState('');
  const [intervalSec, setIntervalSec] = useState(defaultMode === 'prometheus' ? 30 : 15);
  const [dockerEnabled, setDockerEnabled] = useState(true);
  const [scrapeUrl, setScrapeUrl] = useState('');
  const [wanInterface, setWanInterface] = useState('');
  const [routerRole, setRouterRole] = useState<'' | 'gateway' | 'ap'>('');
  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState('');
  const [result, setResult] = useState<CreateHostResponse | null>(null);
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const [activeTab, setActiveTab] = useState<'systemd' | 'binary' | 'windows'>('systemd');

  const handleModeChange = (next: 'agent' | 'prometheus') => {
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
        docker_enabled: sourceType === 'agent' ? dockerEnabled : false,
        source_type: sourceType,
        scrape_url: sourceType === 'prometheus' ? scrapeUrl.trim() : undefined,
        wan_interface: sourceType === 'prometheus' ? wanInterface.trim() : undefined,
        router_role: sourceType === 'prometheus' ? routerRole : undefined,
      });
      onCreated();
      if (sourceType === 'prometheus') {
        onClose();
        return;
      }
      setResult(res);
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to create host');
    } finally {
      setSubmitting(false);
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
    ? activeTab === 'systemd'
      ? result.install_command
      : activeTab === 'binary'
        ? result.binary_command
        : result.powershell_command
    : '';

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-[var(--pg-scrim)] backdrop-blur-xs p-4">
      <div className="pg-card w-full max-w-xl rounded-2xl shadow-2xl overflow-hidden">
        <div className="flex items-center justify-between px-5 py-4 border-b border-[var(--pg-border)]">
          <div className="flex items-center gap-2.5">
            <div className="w-8 h-8 rounded-lg bg-[var(--pg-accent-soft)] border border-[var(--pg-accent-border)] text-[var(--pg-accent)] flex items-center justify-center">
              <Server className="w-4 h-4" />
            </div>
            <div>
              <h2 className="text-sm font-semibold text-[var(--pg-text)]">
                {result ? t('addHost.titleDeploy') : t('addHost.titleCreate')}
              </h2>
              <p className="text-xs text-[var(--pg-text-secondary)]">
                {result
                  ? t('addHost.subDeploy')
                  : sourceType === 'prometheus'
                    ? t('addHost.subProm')
                    : t('addHost.subCreate')}
              </p>
            </div>
          </div>
          <button
            onClick={onClose}
            className="p-1.5 rounded-lg text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)]"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        {!result ? (
          <form onSubmit={handleSubmit} className="p-5 space-y-4">
            <div className="grid grid-cols-2 rounded-lg border border-[var(--pg-border)] bg-[var(--pg-surface-elevated)] p-0.5 text-xs">
              <button
                type="button"
                onClick={() => handleModeChange('agent')}
                className={`py-1.5 rounded-md font-medium transition-colors ${
                  sourceType === 'agent'
                    ? 'bg-[var(--pg-surface)] text-[var(--pg-text)] shadow-xs'
                    : 'text-[var(--pg-text-muted)] hover:text-[var(--pg-text)]'
                }`}
              >
                {t('addHost.modeAgent')}
              </button>
              <button
                type="button"
                onClick={() => handleModeChange('prometheus')}
                className={`py-1.5 rounded-md font-medium transition-colors ${
                  sourceType === 'prometheus'
                    ? 'bg-[var(--pg-surface)] text-[var(--pg-text)] shadow-xs'
                    : 'text-[var(--pg-text-muted)] hover:text-[var(--pg-text)]'
                }`}
              >
                {t('addHost.modeProm')}
              </button>
            </div>

            {error && (
              <div className="rounded-lg bg-[var(--pg-danger-soft)] border border-[var(--pg-danger-border)] px-3.5 py-2.5 text-xs text-[var(--pg-danger)]">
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
                className="pg-input w-full rounded-lg px-3 py-2 text-sm"
                autoFocus
              />
            </div>

            {sourceType === 'prometheus' && (
              <>
                <div>
                  <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                    {t('addHost.scrapeUrl')}
                  </label>
                  <input
                    type="url"
                    required
                    placeholder={t('addHost.scrapeUrlPlaceholder')}
                    value={scrapeUrl}
                    onChange={(e) => setScrapeUrl(e.target.value)}
                    className="pg-input w-full rounded-lg px-3 py-2 text-sm font-mono"
                  />
                </div>
                <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
                  <div>
                    <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                      {t('addHost.routerRole')}
                    </label>
                    <select
                      value={routerRole}
                      onChange={(e) => setRouterRole(e.target.value as '' | 'gateway' | 'ap')}
                      className="pg-input w-full rounded-lg px-3 py-2 text-sm"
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
                      value={wanInterface}
                      onChange={(e) => setWanInterface(e.target.value)}
                      className="pg-input w-full rounded-lg px-3 py-2 text-sm font-mono"
                    />
                  </div>
                </div>
              </>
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
                  className="pg-input w-full rounded-lg px-3 py-2 text-sm"
                />
              </div>
              <div>
                <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                  {t('addHost.interval')}
                </label>
                <select
                  value={intervalSec}
                  onChange={(e) => setIntervalSec(Number(e.target.value))}
                  className="pg-input w-full rounded-lg px-3 py-2 text-sm"
                >
                  <option value={5}>{t('addHost.interval5')}</option>
                  <option value={10}>{t('addHost.interval10')}</option>
                  <option value={15}>{t('addHost.interval15')}</option>
                  <option value={30}>{t('addHost.interval30')}</option>
                  <option value={60}>{t('addHost.interval60')}</option>
                </select>
              </div>
            </div>

            {sourceType === 'agent' && (
              <label className="flex items-center justify-between rounded-xl border border-[var(--pg-border)] bg-[var(--pg-surface-elevated)] px-3.5 py-2.5 cursor-pointer">
                <div>
                  <div className="text-xs font-medium text-[var(--pg-text)]">{t('addHost.docker')}</div>
                  <div className="text-[11px] text-[var(--pg-text-secondary)]">{t('addHost.dockerDesc')}</div>
                </div>
                <input
                  type="checkbox"
                  checked={dockerEnabled}
                  onChange={(e) => setDockerEnabled(e.target.checked)}
                  className="h-4 w-4 accent-[var(--pg-accent)]"
                />
              </label>
            )}

            <div className="flex items-center justify-end gap-2 pt-2">
              <button
                type="button"
                onClick={onClose}
                className="px-3.5 py-2 rounded-lg text-xs font-medium text-[var(--pg-text-secondary)] hover:bg-[var(--pg-surface-hover)] whitespace-nowrap"
              >
                {t('common.cancel')}
              </button>
              <button
                type="submit"
                disabled={submitting || !name.trim() || (sourceType === 'prometheus' && !scrapeUrl.trim())}
                className="px-4 py-2 rounded-lg text-xs font-semibold pg-btn-primary disabled:opacity-50 transition-colors whitespace-nowrap"
              >
                {submitting
                  ? t('common.creating')
                  : sourceType === 'prometheus'
                    ? t('addHost.submitProm')
                    : t('addHost.submit')}
              </button>
            </div>
          </form>
        ) : (
          <div className="p-5 space-y-4">
            <div className="rounded-xl bg-[var(--pg-warn-soft)] border border-[var(--pg-warn-border)] px-3.5 py-2.5 text-xs text-[var(--pg-warn)]">
              {t('addHost.tokenWarn')}
            </div>

            <div className="flex items-center gap-1.5 border-b border-[var(--pg-border)] pb-2 overflow-x-auto">
              {(
                [
                  ['systemd', t('addHost.tabSystemd')],
                  ['binary', t('addHost.tabBinary')],
                  ['windows', t('addHost.tabWindows')],
                ] as const
              ).map(([k, label]) => (
                <button
                  key={k}
                  onClick={() => setActiveTab(k)}
                  className={`px-3 py-1.5 rounded-lg text-xs font-medium transition-colors whitespace-nowrap ${
                    activeTab === k
                      ? 'bg-[var(--pg-surface-elevated)] text-[var(--pg-text)] border border-[var(--pg-border-strong)]'
                      : 'text-[var(--pg-text-muted)] hover:text-[var(--pg-text)]'
                  }`}
                >
                  {label}
                </button>
              ))}
            </div>

            <div className="rounded-xl border border-[var(--pg-border)] bg-[var(--pg-canvas)] p-3.5">
              <div className="flex items-center justify-between mb-2">
                <span className="flex items-center gap-1.5 text-[11px] font-medium text-[var(--pg-text-secondary)]">
                  <Terminal className="w-3.5 h-3.5" /> {t('addHost.command')}
                </span>
                <div className="flex items-center gap-3">
                  {activeTab === 'windows' && (
                    <a
                      href="/downloads/pulsegrid-agent-windows-amd64.exe"
                      download="pulsegrid-agent-windows-amd64.exe"
                      className="flex items-center gap-1 text-xs font-medium text-[var(--pg-accent)] hover:text-[var(--pg-accent-hover)] whitespace-nowrap"
                    >
                      <Download className="w-3.5 h-3.5" />
                      {t('addHost.downloadExe')}
                    </a>
                  )}
                  <button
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

            <div className="rounded-xl border border-[var(--pg-border)] bg-[var(--pg-surface-elevated)] px-3.5 py-2.5 flex items-center justify-between gap-3">
              <div className="min-w-0">
                <div className="text-[11px] text-[var(--pg-text-secondary)]">{t('addHost.hostToken')}</div>
                <div className="text-xs font-mono text-[var(--pg-text)] truncate">{result.token}</div>
              </div>
              <button
                onClick={() => copyText('tok', result.token)}
                className="shrink-0 px-2.5 py-1.5 rounded-lg border border-[var(--pg-border-strong)] text-xs text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] flex items-center gap-1 whitespace-nowrap"
              >
                {copiedKey === 'tok' ? <Check className="w-3.5 h-3.5 text-[var(--pg-ok)]" /> : <Copy className="w-3.5 h-3.5" />}
                {copiedKey === 'tok' ? t('common.copied') : t('addHost.copyToken')}
              </button>
            </div>

            <div className="flex justify-end pt-1">
              <button
                onClick={onClose}
                className="px-4 py-2 rounded-lg text-xs font-semibold pg-btn-primary whitespace-nowrap"
              >
                {t('common.done')}
              </button>
            </div>
          </div>
        )}
      </div>
    </div>
  );
}
