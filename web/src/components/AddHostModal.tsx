import React, { useState } from 'react';
import { Check, Copy, Download, Server, Terminal } from 'lucide-react';
import { api } from '../api/client';
import { useI18n } from '../i18n';
import type { CreateHostResponse } from '../types/monitor';
import { Button, Modal, Segmented, Switch } from './ui';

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

  const formInvalid = !name.trim() || (sourceType === 'prometheus' && !scrapeUrl.trim());

  return (
    <Modal
      maxWidthClass="max-w-xl"
      onClose={onClose}
      icon={
        <div className="w-8 h-8 rounded-[6px] bg-[var(--pg-accent-soft)] border border-[var(--pg-accent-border)] text-[var(--pg-accent)] flex items-center justify-center">
          <Server className="w-4 h-4" />
        </div>
      }
      title={result ? t('addHost.titleDeploy') : t('addHost.titleCreate')}
      subtitle={
        result
          ? t('addHost.subDeploy')
          : sourceType === 'prometheus'
            ? t('addHost.subProm')
            : t('addHost.subCreate')
      }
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
              {submitting
                ? t('common.creating')
                : sourceType === 'prometheus'
                  ? t('addHost.submitProm')
                  : t('addHost.submit')}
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
                  className="pg-input w-full rounded-[6px] px-3 py-2 text-sm font-mono"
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
                    value={wanInterface}
                    onChange={(e) => setWanInterface(e.target.value)}
                    className="pg-input w-full rounded-[6px] px-3 py-2 text-sm font-mono"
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

          {sourceType === 'agent' && (
            <div className="flex items-center justify-between gap-3 rounded-xl border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/50 px-3.5 py-2.5">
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
          <div className="rounded-xl bg-[var(--pg-warn-soft)] border border-[var(--pg-warn-border)] px-3.5 py-2.5 text-xs text-[var(--pg-warn)]">
            {t('addHost.tokenWarn')}
          </div>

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

          <div className="rounded-xl border border-[var(--pg-border-subtle)] bg-[var(--pg-canvas)] p-3.5">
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

          <div className="rounded-xl border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/50 px-3.5 py-2.5 flex items-center justify-between gap-3">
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
