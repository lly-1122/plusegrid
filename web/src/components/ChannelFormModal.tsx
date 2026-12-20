import React, { useState } from 'react';
import { Bell, X } from 'lucide-react';
import { api } from '../api/client';
import { useI18n } from '../i18n';
import type { AlertSeverity, ChannelType, NotificationChannel } from '../types/monitor';

interface ChannelFormModalProps {
  existing?: NotificationChannel | null;
  defaultProxyConfigured: boolean;
  defaultProxyDisplay: string;
  onClose: () => void;
  onSaved: () => void;
}

type ProxyMode = 'direct' | 'default' | 'custom';

export function ChannelFormModal({
  existing,
  defaultProxyConfigured,
  defaultProxyDisplay,
  onClose,
  onSaved,
}: ChannelFormModalProps) {
  const { t } = useI18n();
  const isEdit = Boolean(existing);

  const channelTypes: { value: ChannelType; label: string }[] = [
    { value: 'dingtalk', label: t('chForm.type.dingtalk') },
    { value: 'wecom', label: t('chForm.type.wecom') },
    { value: 'feishu', label: t('chForm.type.feishu') },
    { value: 'telegram', label: t('chForm.type.telegram') },
    { value: 'webhook', label: t('chForm.type.webhook') },
  ];

  const [type, setType] = useState<ChannelType>(existing?.type ?? 'dingtalk');
  const [name, setName] = useState(existing?.name ?? '');
  const [minSeverity, setMinSeverity] = useState<AlertSeverity>(existing?.min_severity ?? 'warning');
  const [notifyOnResolve, setNotifyOnResolve] = useState(existing?.notify_on_resolve ?? true);

  const [urlInput, setUrlInput] = useState('');
  const [replaceURL, setReplaceURL] = useState(!existing?.config?.has_url);

  const [webhookURLInput, setWebhookURLInput] = useState('');
  const [replaceWebhookURL, setReplaceWebhookURL] = useState(!existing?.config?.has_webhook_url);

  const [botTokenInput, setBotTokenInput] = useState('');
  const [replaceBotToken, setReplaceBotToken] = useState(!existing?.config?.has_bot_token);

  const [secretInput, setSecretInput] = useState('');
  const [replaceSecret, setReplaceSecret] = useState(!existing?.config?.has_secret);

  const [chatID, setChatID] = useState(existing?.config?.chat_id ?? '');
  const [apiBaseURL, setApiBaseURL] = useState(existing?.config?.api_base_url ?? '');

  const initialProxyMode: ProxyMode = existing?.has_proxy
    ? 'custom'
    : existing?.use_default_proxy
      ? 'default'
      : 'direct';
  const [proxyMode, setProxyMode] = useState<ProxyMode>(initialProxyMode);
  const [customProxyInput, setCustomProxyInput] = useState(
    existing?.has_proxy && !existing?.has_proxy_auth ? existing.proxy_display : '',
  );
  const [replaceAuthProxy, setReplaceAuthProxy] = useState(!existing?.has_proxy_auth);

  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');

  const buildProxyPayload = (): { proxy_url?: string; use_default_proxy: boolean } => {
    if (proxyMode === 'direct') return { proxy_url: '', use_default_proxy: false };
    if (proxyMode === 'default') return { proxy_url: '', use_default_proxy: true };
    if (isEdit && existing?.has_proxy_auth && !replaceAuthProxy) {
      return { use_default_proxy: false };
    }
    return { proxy_url: customProxyInput.trim(), use_default_proxy: false };
  };

  const buildConfigPayload = (): Record<string, unknown> => {
    const cfg: Record<string, unknown> = {};
    if (type === 'webhook') {
      if (!isEdit || replaceURL) cfg.url = urlInput.trim();
      if (!isEdit || replaceSecret) cfg.secret = secretInput.trim();
    } else if (type === 'telegram') {
      if (!isEdit || replaceBotToken) cfg.bot_token = botTokenInput.trim();
      cfg.chat_id = chatID.trim();
      cfg.api_base_url = apiBaseURL.trim();
    } else {
      if (!isEdit || replaceWebhookURL) cfg.webhook_url = webhookURLInput.trim();
      if ((type === 'dingtalk' || type === 'feishu') && (!isEdit || replaceSecret)) {
        cfg.secret = secretInput.trim();
      }
    }
    return cfg;
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setSaving(true);
    try {
      const proxyPayload = buildProxyPayload();
      const cfgPayload = buildConfigPayload();
      if (isEdit && existing) {
        await api.updateAlertChannel(existing.id, {
          name: name.trim(),
          min_severity: minSeverity,
          notify_on_resolve: notifyOnResolve,
          config: cfgPayload,
          ...proxyPayload,
        });
      } else {
        await api.createAlertChannel({
          name: name.trim(),
          type,
          enabled: true,
          min_severity: minSeverity,
          notify_on_resolve: notifyOnResolve,
          config: cfgPayload,
          ...proxyPayload,
        });
      }
      onSaved();
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to save channel');
    } finally {
      setSaving(false);
    }
  };

  return (
    <div className="fixed inset-0 z-50 flex items-center justify-center bg-[var(--pg-scrim)] backdrop-blur-xs p-4 overflow-y-auto">
      <div className="pg-card w-full max-w-xl rounded-2xl shadow-2xl overflow-hidden my-auto">
        <div className="flex items-center justify-between px-5 py-4 border-b border-[var(--pg-border)]">
          <div className="flex items-center gap-2.5">
            <div className="w-8 h-8 rounded-lg bg-[var(--pg-accent-soft)] border border-[var(--pg-accent-border)] text-[var(--pg-accent)] flex items-center justify-center">
              <Bell className="w-4 h-4" />
            </div>
            <div>
              <h2 className="text-sm font-semibold text-[var(--pg-text)]">
                {isEdit ? t('chForm.titleEdit') : t('chForm.titleCreate')}
              </h2>
              <p className="text-xs text-[var(--pg-text-secondary)]">{t('chForm.subtitle')}</p>
            </div>
          </div>
          <button
            onClick={onClose}
            className="p-1.5 rounded-lg text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)]"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        <form onSubmit={handleSubmit} className="p-5 space-y-4 max-h-[82vh] overflow-y-auto">
          {error && (
            <div className="rounded-lg bg-[var(--pg-danger-soft)] border border-[var(--pg-danger-border)] px-3.5 py-2.5 text-xs text-[var(--pg-danger)]">
              {error}
            </div>
          )}

          <div>
            <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
              {t('chForm.type')}
            </label>
            <div className="grid grid-cols-5 gap-1.5">
              {channelTypes.map((ct) => (
                <button
                  key={ct.value}
                  type="button"
                  disabled={isEdit && ct.value !== type}
                  onClick={() => setType(ct.value)}
                  className={`px-2 py-1.5 rounded-lg border text-xs font-medium transition-colors disabled:opacity-45 whitespace-nowrap ${
                    type === ct.value
                      ? 'border-[var(--pg-accent-border)] bg-[var(--pg-accent-soft)] text-[var(--pg-accent)]'
                      : 'border-[var(--pg-border)] bg-[var(--pg-surface-elevated)] text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)]'
                  }`}
                >
                  {ct.label}
                </button>
              ))}
            </div>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                {t('chForm.name')}
              </label>
              <input
                type="text"
                required
                maxLength={80}
                placeholder={t('chForm.namePlaceholder')}
                value={name}
                onChange={(e) => setName(e.target.value)}
                className="pg-input w-full rounded-lg px-3 py-2 text-sm"
                autoFocus
              />
            </div>
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                {t('chForm.minSeverity')}
              </label>
              <select
                value={minSeverity}
                onChange={(e) => setMinSeverity(e.target.value as AlertSeverity)}
                className="pg-input w-full rounded-lg px-3 py-2 text-xs"
              >
                <option value="warning">{t('chForm.minWarnCrit')}</option>
                <option value="critical">{t('chForm.minCritOnly')}</option>
              </select>
            </div>
          </div>

          {type === 'telegram' && (
            <div className="space-y-3">
              <div>
                <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                  {t('chForm.botToken')}
                </label>
                {isEdit && existing?.config?.has_bot_token && !replaceBotToken ? (
                  <div className="flex items-center justify-between gap-2 rounded-lg border border-[var(--pg-border)] bg-[var(--pg-canvas)] px-3 py-2">
                    <span className="text-xs font-mono text-[var(--pg-text-secondary)] truncate">
                      {existing.config.bot_token_masked}{' '}
                      <span className="font-sans text-[var(--pg-ok)]">({t('common.saved')})</span>
                    </span>
                    <button
                      type="button"
                      onClick={() => setReplaceBotToken(true)}
                      className="text-xs text-[var(--pg-accent)] hover:text-[var(--pg-accent-hover)] shrink-0 whitespace-nowrap"
                    >
                      {t('common.replace')}
                    </button>
                  </div>
                ) : (
                  <div className="space-y-1">
                    <input
                      type="password"
                      required={!isEdit}
                      placeholder="123456:ABC-DEF..."
                      value={botTokenInput}
                      onChange={(e) => setBotTokenInput(e.target.value)}
                      className="pg-input w-full rounded-lg px-3 py-2 text-xs font-mono"
                    />
                    {isEdit && existing?.config?.has_bot_token && (
                      <button
                        type="button"
                        onClick={() => setReplaceBotToken(false)}
                        className="text-[11px] text-[var(--pg-accent)] hover:text-[var(--pg-accent-hover)]"
                      >
                        {t('chForm.keepToken')}
                      </button>
                    )}
                  </div>
                )}
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
                <div>
                  <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                    {t('chForm.chatId')}
                  </label>
                  <input
                    type="text"
                    required
                    placeholder="-1001234567890"
                    value={chatID}
                    onChange={(e) => setChatID(e.target.value)}
                    className="pg-input w-full rounded-lg px-3 py-2 text-xs font-mono"
                  />
                </div>
                <div>
                  <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                    {t('chForm.apiBaseUrl')}
                  </label>
                  <input
                    type="text"
                    placeholder="https://api.telegram.org"
                    value={apiBaseURL}
                    onChange={(e) => setApiBaseURL(e.target.value)}
                    className="pg-input w-full rounded-lg px-3 py-2 text-xs font-mono"
                  />
                </div>
              </div>
            </div>
          )}

          {type === 'webhook' && (
            <div className="space-y-3">
              <div>
                <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                  {t('chForm.webhookUrl')}
                </label>
                {isEdit && existing?.config?.has_url && !replaceURL ? (
                  <div className="flex items-center justify-between gap-2 rounded-lg border border-[var(--pg-border)] bg-[var(--pg-canvas)] px-3 py-2">
                    <span className="text-xs font-mono text-[var(--pg-text-secondary)] truncate">
                      {existing.config.url_display}{' '}
                      <span className="font-sans text-[var(--pg-ok)]">({t('common.saved')})</span>
                    </span>
                    <button
                      type="button"
                      onClick={() => setReplaceURL(true)}
                      className="text-xs text-[var(--pg-accent)] hover:text-[var(--pg-accent-hover)] shrink-0 whitespace-nowrap"
                    >
                      {t('common.replace')}
                    </button>
                  </div>
                ) : (
                  <div className="space-y-1">
                    <input
                      type="url"
                      required={!isEdit}
                      placeholder="https://hooks.example.com/pulsegrid"
                      value={urlInput}
                      onChange={(e) => setUrlInput(e.target.value)}
                      className="pg-input w-full rounded-lg px-3 py-2 text-xs font-mono"
                    />
                    {isEdit && existing?.config?.has_url && (
                      <button
                        type="button"
                        onClick={() => setReplaceURL(false)}
                        className="text-[11px] text-[var(--pg-accent)] hover:text-[var(--pg-accent-hover)]"
                      >
                        {t('chForm.keepUrl')}
                      </button>
                    )}
                  </div>
                )}
              </div>

              <div>
                <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                  {t('chForm.hmacSecret')}
                </label>
                {isEdit && existing?.config?.has_secret && !replaceSecret ? (
                  <div className="flex items-center justify-between gap-2 rounded-lg border border-[var(--pg-border)] bg-[var(--pg-canvas)] px-3 py-2">
                    <span className="text-xs text-[var(--pg-ok)]">{t('chForm.secretSaved')}</span>
                    <button
                      type="button"
                      onClick={() => setReplaceSecret(true)}
                      className="text-xs text-[var(--pg-accent)] hover:text-[var(--pg-accent-hover)] whitespace-nowrap"
                    >
                      {t('common.replaceOrClear')}
                    </button>
                  </div>
                ) : (
                  <input
                    type="password"
                    placeholder={t('chForm.unsignedPlaceholder')}
                    value={secretInput}
                    onChange={(e) => setSecretInput(e.target.value)}
                    className="pg-input w-full rounded-lg px-3 py-2 text-xs font-mono"
                  />
                )}
              </div>
            </div>
          )}

          {(type === 'dingtalk' || type === 'wecom' || type === 'feishu') && (
            <div className="space-y-3">
              <div>
                <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                  {t('chForm.robotWebhookUrl')}
                </label>
                {isEdit && existing?.config?.has_webhook_url && !replaceWebhookURL ? (
                  <div className="flex items-center justify-between gap-2 rounded-lg border border-[var(--pg-border)] bg-[var(--pg-canvas)] px-3 py-2">
                    <span className="text-xs font-mono text-[var(--pg-text-secondary)] truncate">
                      {existing.config.webhook_url_display}{' '}
                      <span className="font-sans text-[var(--pg-ok)]">({t('common.saved')})</span>
                    </span>
                    <button
                      type="button"
                      onClick={() => setReplaceWebhookURL(true)}
                      className="text-xs text-[var(--pg-accent)] hover:text-[var(--pg-accent-hover)] shrink-0 whitespace-nowrap"
                    >
                      {t('common.replace')}
                    </button>
                  </div>
                ) : (
                  <div className="space-y-1">
                    <input
                      type="url"
                      required={!isEdit}
                      placeholder={
                        type === 'dingtalk'
                          ? 'https://oapi.dingtalk.com/robot/send?access_token=...'
                          : type === 'wecom'
                            ? 'https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...'
                            : 'https://open.feishu.cn/open-apis/bot/v2/hook/...'
                      }
                      value={webhookURLInput}
                      onChange={(e) => setWebhookURLInput(e.target.value)}
                      className="pg-input w-full rounded-lg px-3 py-2 text-xs font-mono"
                    />
                    {isEdit && existing?.config?.has_webhook_url && (
                      <button
                        type="button"
                        onClick={() => setReplaceWebhookURL(false)}
                        className="text-[11px] text-[var(--pg-accent)] hover:text-[var(--pg-accent-hover)]"
                      >
                        {t('chForm.keepUrl')}
                      </button>
                    )}
                  </div>
                )}
              </div>

              {(type === 'dingtalk' || type === 'feishu') && (
                <div>
                  <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                    {t('chForm.signingSecret')}
                  </label>
                  {isEdit && existing?.config?.has_secret && !replaceSecret ? (
                    <div className="flex items-center justify-between gap-2 rounded-lg border border-[var(--pg-border)] bg-[var(--pg-canvas)] px-3 py-2">
                      <span className="text-xs text-[var(--pg-ok)]">{t('chForm.secretSaved')}</span>
                      <button
                        type="button"
                        onClick={() => setReplaceSecret(true)}
                        className="text-xs text-[var(--pg-accent)] hover:text-[var(--pg-accent-hover)] whitespace-nowrap"
                      >
                        {t('common.replaceOrClear')}
                      </button>
                    </div>
                  ) : (
                    <input
                      type="password"
                      placeholder={t('chForm.signingPlaceholder')}
                      value={secretInput}
                      onChange={(e) => setSecretInput(e.target.value)}
                      className="pg-input w-full rounded-lg px-3 py-2 text-xs font-mono"
                    />
                  )}
                </div>
              )}
            </div>
          )}

          {/* Proxy Section */}
          <div className="rounded-xl border border-[var(--pg-border)] bg-[var(--pg-surface-elevated)]/60 p-3.5 space-y-2.5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <span className="text-xs font-medium text-[var(--pg-text)]">
                {t('chForm.outboundProxy')}
              </span>
              <div className="inline-flex rounded-lg border border-[var(--pg-border)] bg-[var(--pg-canvas)] p-0.5 text-[11px]">
                {(
                  [
                    ['direct', t('monForm.proxyDirect')],
                    ['default', t('monForm.proxyDefault')],
                    ['custom', t('monForm.proxyCustom')],
                  ] as const
                ).map(([m, label]) => (
                  <button
                    key={m}
                    type="button"
                    onClick={() => setProxyMode(m)}
                    className={`px-2.5 py-1 rounded-md font-medium transition-colors whitespace-nowrap ${
                      proxyMode === m
                        ? 'bg-[var(--pg-surface-elevated)] text-[var(--pg-text)]'
                        : 'text-[var(--pg-text-muted)] hover:text-[var(--pg-text)]'
                    }`}
                  >
                    {label}
                  </button>
                ))}
              </div>
            </div>

            {proxyMode === 'default' && (
              <div className="text-xs text-[var(--pg-text-secondary)]">
                {defaultProxyConfigured ? (
                  <span>
                    {t('monForm.usesDefaultProxy')}{' '}
                    <code className="font-mono text-[var(--pg-info)]">{defaultProxyDisplay}</code>
                  </span>
                ) : (
                  <span className="text-[var(--pg-warn)]">{t('chForm.proxyDefaultUnset')}</span>
                )}
              </div>
            )}

            {proxyMode === 'custom' && (
              <div>
                {isEdit && existing?.has_proxy_auth && !replaceAuthProxy ? (
                  <div className="flex items-center justify-between gap-2 rounded-lg border border-[var(--pg-border)] bg-[var(--pg-canvas)] px-3 py-2">
                    <span className="text-xs font-mono text-[var(--pg-text-secondary)] truncate">
                      {existing.proxy_display}{' '}
                      <span className="font-sans text-[var(--pg-ok)]">
                        ({t('common.credentialsSaved')})
                      </span>
                    </span>
                    <button
                      type="button"
                      onClick={() => {
                        setReplaceAuthProxy(true);
                        setCustomProxyInput('');
                      }}
                      className="text-xs text-[var(--pg-accent)] hover:text-[var(--pg-accent-hover)] shrink-0 whitespace-nowrap"
                    >
                      {t('common.replace')}
                    </button>
                  </div>
                ) : (
                  <input
                    type="text"
                    placeholder="socks5h://host:1080 or socks5h://user:pass@host:1080 or http://host:8080"
                    value={customProxyInput}
                    onChange={(e) => setCustomProxyInput(e.target.value)}
                    className="pg-input w-full rounded-lg px-3 py-2 text-xs font-mono"
                  />
                )}
              </div>
            )}
          </div>

          <label className="flex items-center justify-between rounded-xl border border-[var(--pg-border)] bg-[var(--pg-surface-elevated)] px-3.5 py-2.5 cursor-pointer">
            <div>
              <div className="text-xs font-medium text-[var(--pg-text)]">
                {t('chForm.notifyResolve')}
              </div>
              <div className="text-[11px] text-[var(--pg-text-muted)]">
                {t('chForm.notifyResolveDesc')}
              </div>
            </div>
            <input
              type="checkbox"
              checked={notifyOnResolve}
              onChange={(e) => setNotifyOnResolve(e.target.checked)}
              className="h-4 w-4 accent-[var(--pg-accent)]"
            />
          </label>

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
              {saving ? t('common.saving') : isEdit ? t('common.saveChanges') : t('chForm.createBtn')}
            </button>
          </div>
        </form>
      </div>
    </div>
  );
}
