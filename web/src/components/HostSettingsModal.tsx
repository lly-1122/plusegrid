import React, { useState } from 'react';
import { Check, Copy, KeyRound, Trash2 } from 'lucide-react';
import { api } from '../api/client';
import { useI18n } from '../i18n';
import type { HostOverview } from '../types/monitor';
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
      setConfirmDelete(false);
    }
  };

  return (
    <>
      <Modal
        maxWidthClass="max-w-lg"
        onClose={onClose}
        disableEscape={confirmDelete}
        title={isProm ? t('hostSettings.deviceTitle') : t('hostSettings.title')}
        subtitle={isProm ? t('hostSettings.deviceSubtitle') : t('hostSettings.subtitle')}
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
                    onChange={(e) => setRouterRole(e.target.value as '' | 'gateway' | 'ap' | 'generic')}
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
                    value={wanInterface}
                    onChange={(e) => setWanInterface(e.target.value)}
                    placeholder={t('addHost.wanIfacePlaceholder')}
                    className="pg-input w-full rounded-[6px] px-3 py-2 text-sm font-mono"
                  />
                </div>
              </div>
            </>
          ) : (
            <>
              <div className="flex items-center justify-between gap-3 rounded-xl border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/50 px-3.5 py-2.5">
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
              <div className="rounded-xl border border-[var(--pg-border-subtle)] p-3.5 space-y-2.5">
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
