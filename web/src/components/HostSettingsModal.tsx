import React, { useState } from 'react';
import { Check, Copy, KeyRound, Trash2, X } from 'lucide-react';
import { api } from '../api/client';
import { useI18n } from '../i18n';
import type { HostOverview } from '../types/monitor';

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
  const [name, setName] = useState(host.name);
  const [tagsRaw, setTagsRaw] = useState(host.tags.join(', '));
  const [intervalSec, setIntervalSec] = useState(host.config.interval_sec || (isProm ? 30 : 15));
  const [dockerEnabled, setDockerEnabled] = useState(host.config.docker_enabled);
  const [scrapeUrl, setScrapeUrl] = useState(host.config.scrape_url ?? '');
  const [wanInterface, setWanInterface] = useState(host.config.wan_interface ?? '');
  const [routerRole, setRouterRole] = useState<'' | 'gateway' | 'ap' | 'generic'>(host.config.router_role ?? '');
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
        ...(isProm
          ? {
              source_type: 'prometheus',
              scrape_url: scrapeUrl.trim(),
              wan_interface: wanInterface.trim(),
              router_role: routerRole,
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

  const handleRotate = async () => {
    setError('');
    setRotating(true);
    try {
      const res = await api.rotateHostToken(host.id);
      setRotatedCmd(host.os === 'windows' ? res.powershell_command : res.install_command);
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
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-[var(--pg-scrim)] backdrop-blur-xs p-4">
      <div className="pg-card w-full max-w-lg rounded-2xl shadow-2xl overflow-hidden">
        <div className="flex items-center justify-between px-5 py-4 border-b border-[var(--pg-border)]">
          <div>
            <h2 className="text-sm font-semibold text-[var(--pg-text)]">
              {isProm ? t('hostSettings.deviceTitle') : t('hostSettings.title')}
            </h2>
            <p className="text-xs text-[var(--pg-text-secondary)]">
              {isProm ? t('hostSettings.deviceSubtitle') : t('hostSettings.subtitle')}
            </p>
          </div>
          <button
            onClick={onClose}
            className="p-1.5 rounded-lg text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)]"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <form onSubmit={handleSave} className="p-5 space-y-4">
          {error && (
            <div className="rounded-lg bg-[var(--pg-danger-soft)] border border-[var(--pg-danger-border)] px-3.5 py-2 text-xs text-[var(--pg-danger)]">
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
              className="pg-input w-full rounded-lg px-3 py-2 text-sm"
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
                className="pg-input w-full rounded-lg px-3 py-2 text-sm"
              />
            </div>
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                {t('hostSettings.interval')}
              </label>
              <select
                value={intervalSec}
                onChange={(e) => setIntervalSec(Number(e.target.value))}
                className="pg-input w-full rounded-lg px-3 py-2 text-sm"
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
            <>
              <div>
                <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                  {t('addHost.scrapeUrl')}
                </label>
                <input
                  type="url"
                  required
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
                    onChange={(e) => setRouterRole(e.target.value as '' | 'gateway' | 'ap' | 'generic')}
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
                    value={wanInterface}
                    onChange={(e) => setWanInterface(e.target.value)}
                    placeholder={t('addHost.wanIfacePlaceholder')}
                    className="pg-input w-full rounded-lg px-3 py-2 text-sm font-mono"
                  />
                </div>
              </div>
            </>
          ) : (
            <>
              <label className="flex items-center justify-between rounded-xl border border-[var(--pg-border)] bg-[var(--pg-surface-elevated)] px-3.5 py-2.5 cursor-pointer">
                <span className="text-xs font-medium text-[var(--pg-text)]">
                  {t('hostSettings.enableDocker')}
                </span>
                <input
                  type="checkbox"
                  checked={dockerEnabled}
                  onChange={(e) => setDockerEnabled(e.target.checked)}
                  className="h-4 w-4 accent-[var(--pg-accent)]"
                />
              </label>

              {/* Token rotation */}
              <div className="rounded-xl border border-[var(--pg-border)] p-3.5 space-y-2.5">
                <div className="flex items-center justify-between gap-2">
                  <div>
                    <div className="text-xs font-medium text-[var(--pg-text)]">
                      {t('hostSettings.agentToken')}
                    </div>
                    <div className="text-[11px] text-[var(--pg-text-secondary)]">
                      {t('hostSettings.rotateDesc')}
                    </div>
                  </div>
                  <button
                    type="button"
                    onClick={handleRotate}
                    disabled={rotating}
                    className="px-3 py-1.5 rounded-lg border border-[var(--pg-border-strong)] text-xs font-medium text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] flex items-center gap-1.5 whitespace-nowrap"
                  >
                    <KeyRound className="w-3.5 h-3.5" />
                    {rotating ? t('hostSettings.rotating') : t('hostSettings.rotate')}
                  </button>
                </div>
                {rotatedCmd && (
                  <div className="rounded-lg bg-[var(--pg-canvas)] border border-[var(--pg-border)] p-2.5 space-y-1.5">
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

          {/* Danger zone */}
          <div className="flex items-center justify-between pt-2 border-t border-[var(--pg-border)] gap-2">
            {!confirmDelete ? (
              <button
                type="button"
                onClick={() => setConfirmDelete(true)}
                className="text-xs font-medium text-[var(--pg-danger)] hover:text-[var(--pg-danger)] flex items-center gap-1.5 whitespace-nowrap"
              >
                <Trash2 className="w-3.5 h-3.5" /> {t('hostSettings.deleteHost')}
              </button>
            ) : (
              <div className="flex items-center gap-2 flex-wrap">
                <span className="text-xs text-[var(--pg-danger)]">{t('hostSettings.deleteConfirm')}</span>
                <button
                  type="button"
                  onClick={handleDelete}
                  disabled={deleting}
                  className="px-2.5 py-1 rounded-md bg-[var(--pg-danger-solid)] text-[var(--pg-danger-fg)] text-xs font-semibold whitespace-nowrap"
                >
                  {deleting ? t('common.deleting') : t('common.confirm')}
                </button>
                <button
                  type="button"
                  onClick={() => setConfirmDelete(false)}
                  className="text-xs text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)]"
                >
                  {t('common.cancel')}
                </button>
              </div>
            )}

            <div className="flex items-center gap-2 shrink-0">
              <button
                type="button"
                onClick={onClose}
                className="px-3 py-1.5 rounded-lg text-xs text-[var(--pg-text-secondary)] hover:bg-[var(--pg-surface-hover)] whitespace-nowrap"
              >
                {t('common.cancel')}
              </button>
              <button
                type="submit"
                disabled={saving}
                className="px-4 py-1.5 rounded-lg text-xs font-semibold pg-btn-primary whitespace-nowrap"
              >
                {saving ? t('common.saving') : t('common.saveChanges')}
              </button>
            </div>
          </div>
        </form>
      </div>
    </div>
  );
}
