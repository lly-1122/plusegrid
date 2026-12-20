import React, { useState } from 'react';
import { ShieldAlert, X } from 'lucide-react';
import { api } from '../api/client';
import { useI18n } from '../i18n';
import type {
  AlertRule,
  AlertRuleType,
  AlertSeverity,
  NotificationChannel,
} from '../types/monitor';

interface RuleFormModalProps {
  existing?: AlertRule | null;
  channels: NotificationChannel[];
  onClose: () => void;
  onSaved: () => void;
}

const RULE_TYPE_META: { value: AlertRuleType; unit?: string; min?: number; max?: number; defaultThreshold: number; defaultDuration: number }[] = [
  { value: 'host_offline', defaultThreshold: 0, defaultDuration: 0 },
  { value: 'host_cpu', unit: '%', min: 1, max: 100, defaultThreshold: 90, defaultDuration: 180 },
  { value: 'host_mem', unit: '%', min: 1, max: 100, defaultThreshold: 90, defaultDuration: 180 },
  { value: 'host_disk', unit: '%', min: 1, max: 100, defaultThreshold: 90, defaultDuration: 60 },
  { value: 'container_abnormal', defaultThreshold: 0, defaultDuration: 60 },
  { value: 'probe_down', defaultThreshold: 0, defaultDuration: 0 },
  { value: 'probe_ssl', unit: 'd', min: 0, max: 365, defaultThreshold: 14, defaultDuration: 0 },
  { value: 'router_conntrack', unit: 'entries', min: 100, max: 1000000, defaultThreshold: 4000, defaultDuration: 120 },
  { value: 'router_softirq', unit: '%', min: 1, max: 100, defaultThreshold: 50, defaultDuration: 120 },
  { value: 'router_guard', defaultThreshold: 0, defaultDuration: 60 },
];

export function RuleFormModal({ existing, channels, onClose, onSaved }: RuleFormModalProps) {
  const { t, ruleTypeLabel, severityLabel } = useI18n();
  const isEdit = Boolean(existing);

  const [ruleType, setRuleType] = useState<AlertRuleType>(existing?.rule_type ?? 'host_cpu');
  const [name, setName] = useState(existing?.name ?? '');
  const [severity, setSeverity] = useState<AlertSeverity>(existing?.severity ?? 'warning');
  const [threshold, setThreshold] = useState<number>(existing?.threshold ?? 90);
  const [durationSec, setDurationSec] = useState<number>(existing?.duration_sec ?? 180);
  const [tagsRaw, setTagsRaw] = useState((existing?.scope?.tags ?? []).join(', '));
  const [groupsRaw, setGroupsRaw] = useState((existing?.scope?.groups ?? []).join(', '));
  const [selectedChannels, setSelectedChannels] = useState<string[]>(existing?.channel_ids ?? []);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');

  const typeMeta = RULE_TYPE_META.find((o) => o.value === ruleType) ?? RULE_TYPE_META[0];
  const needsThreshold = Boolean(typeMeta.unit);
  const isHostRule =
    ruleType === 'host_offline' ||
    ruleType === 'host_cpu' ||
    ruleType === 'host_mem' ||
    ruleType === 'host_disk' ||
    ruleType === 'container_abnormal' ||
    ruleType === 'router_conntrack' ||
    ruleType === 'router_softirq' ||
    ruleType === 'router_guard';

  const handleTypeChange = (next: AlertRuleType) => {
    setRuleType(next);
    const meta = RULE_TYPE_META.find((o) => o.value === next);
    if (meta && !isEdit) {
      setThreshold(meta.defaultThreshold);
      setDurationSec(meta.defaultDuration);
    }
  };

  const toggleChannel = (id: string) => {
    setSelectedChannels((prev) =>
      prev.includes(id) ? prev.filter((c) => c !== id) : [...prev, id],
    );
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setSaving(true);
    try {
      const tags = tagsRaw
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean);
      const groups = groupsRaw
        .split(',')
        .map((s) => s.trim())
        .filter(Boolean);

      const scope = isHostRule
        ? { ...(existing?.scope ?? {}), tags }
        : { ...(existing?.scope ?? {}), groups };

      if (isEdit && existing) {
        await api.updateAlertRule(existing.id, {
          name: name.trim(),
          severity,
          threshold: needsThreshold ? threshold : 0,
          duration_sec: durationSec,
          scope,
          channel_ids: selectedChannels,
        });
      } else {
        await api.createAlertRule({
          name: name.trim(),
          rule_type: ruleType,
          severity,
          threshold: needsThreshold ? threshold : 0,
          duration_sec: durationSec,
          scope,
          channel_ids: selectedChannels,
          enabled: true,
        });
      }
      onSaved();
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to save rule');
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-[var(--pg-scrim)] backdrop-blur-xs p-4 overflow-y-auto">
      <div className="pg-card w-full max-w-lg rounded-2xl shadow-2xl overflow-hidden my-auto">
        <div className="flex items-center justify-between px-5 py-4 border-b border-[var(--pg-border)]">
          <div className="flex items-center gap-2.5">
            <div className="w-8 h-8 rounded-lg bg-[var(--pg-warn-soft)] border border-[var(--pg-warn-border)] text-[var(--pg-warn)] flex items-center justify-center">
              <ShieldAlert className="w-4 h-4" />
            </div>
            <div>
              <h2 className="text-sm font-semibold text-[var(--pg-text)]">
                {isEdit ? t('ruleForm.titleEdit') : t('ruleForm.titleCreate')}
              </h2>
              <p className="text-xs text-[var(--pg-text-secondary)]">{t('ruleForm.subtitle')}</p>
            </div>
          </div>
          <button
            onClick={onClose}
            className="p-1.5 rounded-lg text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)]"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <form onSubmit={handleSubmit} className="p-5 space-y-4">
          {error && (
            <div className="rounded-lg bg-[var(--pg-danger-soft)] border border-[var(--pg-danger-border)] px-3.5 py-2.5 text-xs text-[var(--pg-danger)]">
              {error}
            </div>
          )}

          <div>
            <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
              {t('ruleForm.name')}
            </label>
            <input
              type="text"
              required
              maxLength={80}
              placeholder={t('ruleForm.namePlaceholder')}
              value={name}
              onChange={(e) => setName(e.target.value)}
              className="pg-input w-full rounded-lg px-3 py-2 text-sm"
              autoFocus
            />
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                {t('ruleForm.conditionType')}
              </label>
              <select
                value={ruleType}
                disabled={isEdit}
                onChange={(e) => handleTypeChange(e.target.value as AlertRuleType)}
                className="pg-input w-full rounded-lg px-3 py-2 text-xs disabled:opacity-60"
              >
                {RULE_TYPE_META.map((opt) => (
                  <option key={opt.value} value={opt.value}>
                    {ruleTypeLabel(opt.value)}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                {t('ruleForm.severity')}
              </label>
              <select
                value={severity}
                onChange={(e) => setSeverity(e.target.value as AlertSeverity)}
                className="pg-input w-full rounded-lg px-3 py-2 text-xs"
              >
                <option value="warning">{severityLabel('warning')}</option>
                <option value="critical">{severityLabel('critical')}</option>
              </select>
            </div>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            {needsThreshold && (
              <div>
                <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                  {t('ruleForm.threshold', { unit: typeMeta.unit ?? '%' })}
                </label>
                <input
                  type="number"
                  min={typeMeta.min ?? 1}
                  max={typeMeta.max ?? 100}
                  value={threshold}
                  onChange={(e) => setThreshold(Number(e.target.value))}
                  className="pg-input w-full rounded-lg px-3 py-2 text-xs tabular-nums"
                />
              </div>
            )}
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                {t('ruleForm.duration')}
              </label>
              <input
                type="number"
                min={0}
                max={86400}
                value={durationSec}
                onChange={(e) => setDurationSec(Number(e.target.value))}
                className="pg-input w-full rounded-lg px-3 py-2 text-xs tabular-nums"
              />
            </div>
          </div>

          <div>
            <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
              {isHostRule ? t('ruleForm.hostTags') : t('ruleForm.monGroups')}
            </label>
            <input
              type="text"
              placeholder={isHostRule ? t('ruleForm.hostTagsPlaceholder') : t('ruleForm.monGroupsPlaceholder')}
              value={isHostRule ? tagsRaw : groupsRaw}
              onChange={(e) => (isHostRule ? setTagsRaw(e.target.value) : setGroupsRaw(e.target.value))}
              className="pg-input w-full rounded-lg px-3 py-2 text-xs"
            />
          </div>

          {channels.length > 0 && (
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                {t('ruleForm.channels')}
              </label>
              <div className="flex flex-wrap gap-1.5">
                {channels.map((ch) => {
                  const active = selectedChannels.includes(ch.id);
                  return (
                    <button
                      key={ch.id}
                      type="button"
                      onClick={() => toggleChannel(ch.id)}
                      className={`px-2.5 py-1 rounded-lg border text-xs transition-colors ${
                        active
                          ? 'border border-[var(--pg-accent-border)] bg-[var(--pg-accent-soft)] text-[var(--pg-accent)]'
                          : 'border-[var(--pg-border)] bg-[var(--pg-surface-elevated)] text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)]'
                      }`}
                    >
                      {ch.name}
                    </button>
                  );
                })}
              </div>
            </div>
          )}

          <div className="flex items-center justify-end gap-2 pt-2 border-t border-[var(--pg-border)]">
            <button
              type="button"
              onClick={onClose}
              className="px-3.5 py-2 rounded-lg text-xs font-medium text-[var(--pg-text-secondary)] hover:bg-[var(--pg-surface-hover)] whitespace-nowrap"
            >
              {t('common.cancel')}
            </button>
            <button
              type="submit"
              disabled={saving || !name.trim()}
              className="px-4 py-2 rounded-lg text-xs font-semibold pg-btn-primary disabled:opacity-50 whitespace-nowrap"
            >
              {saving ? t('common.saving') : isEdit ? t('common.saveChanges') : t('ruleForm.createBtn')}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
