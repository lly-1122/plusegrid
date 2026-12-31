import React, { useState } from 'react';
import { CheckCircle2, Globe, Lock, Network, Play, ShieldAlert, XCircle } from 'lucide-react';
import { api } from '../api/client';
import { useI18n } from '../i18n';
import type { Monitor, MonitorType, ProbeOutcome } from '../types/monitor';
import { Button, Modal, Segmented, Switch } from './ui';

interface MonitorFormModalProps {
  existing?: Monitor | null;
  defaultProxyConfigured: boolean;
  defaultProxyDisplay: string;
  onClose: () => void;
  onSaved: () => void;
}

type ProxyMode = 'direct' | 'default' | 'custom';

export function MonitorFormModal({
  existing,
  defaultProxyConfigured,
  defaultProxyDisplay,
  onClose,
  onSaved,
}: MonitorFormModalProps) {
  const { t } = useI18n();
  const isEdit = Boolean(existing);

  const [type, setType] = useState<MonitorType>(existing?.type ?? 'http');
  const [name, setName] = useState(existing?.name ?? '');
  const [target, setTarget] = useState(existing?.target ?? '');
  const [groupName, setGroupName] = useState(existing?.group_name ?? '');
  const [intervalSec, setIntervalSec] = useState(existing?.interval_sec ?? 60);
  const [timeoutSec, setTimeoutSec] = useState(existing?.timeout_sec ?? 10);
  const [retryCount, setRetryCount] = useState(existing?.retry_count ?? 1);
  const [failureThreshold, setFailureThreshold] = useState(existing?.failure_threshold ?? 3);
  const [recoveryThreshold, setRecoveryThreshold] = useState(existing?.recovery_threshold ?? 1);

  const [method, setMethod] = useState<'GET' | 'HEAD'>(existing?.config?.method ?? 'GET');
  const [expectedStatus, setExpectedStatus] = useState<number>(existing?.config?.expected_status ?? 0);
  const [keyword, setKeyword] = useState(existing?.config?.keyword ?? '');
  const [followRedirects, setFollowRedirects] = useState(
    existing?.config?.follow_redirects !== undefined ? existing.config.follow_redirects : true,
  );
  const [insecureSkipVerify, setInsecureSkipVerify] = useState(
    existing?.config?.insecure_skip_verify ?? false,
  );
  const [tlsServerName, setTlsServerName] = useState(existing?.config?.tls_server_name ?? '');
  const [certWarnDays, setCertWarnDays] = useState(existing?.config?.cert_warn_days ?? 14);

  const initialProxyMode: ProxyMode = existing?.has_proxy
    ? 'custom'
    : existing?.use_default_proxy
      ? 'default'
      : 'direct';
  const [proxyMode, setProxyMode] = useState<ProxyMode>(initialProxyMode);
  const [customProxyInput, setCustomProxyInput] = useState(
    existing?.has_proxy && !existing?.has_proxy_auth ? existing.proxy_display : '',
  );
  const [replacingAuthProxy, setReplacingAuthProxy] = useState(!existing?.has_proxy_auth);

  const [submitting, setSubmitting] = useState(false);
  const [testing, setTesting] = useState(false);
  const [testOutcome, setTestOutcome] = useState<ProbeOutcome | null>(null);
  const [error, setError] = useState('');

  const showTLSOptions =
    type === 'tls' || (type === 'http' && target.trim().toLowerCase().startsWith('https://'));

  const buildConfig = () => ({
    method,
    expected_status: Number.isFinite(expectedStatus) ? expectedStatus : 0,
    keyword: keyword.trim(),
    follow_redirects: followRedirects,
    insecure_skip_verify: insecureSkipVerify,
    tls_server_name: tlsServerName.trim(),
    cert_warn_days: certWarnDays,
  });

  const resolveProxyFieldForSubmit = (): { proxy_url?: string; use_default_proxy: boolean } => {
    if (proxyMode === 'direct') {
      return { proxy_url: '', use_default_proxy: false };
    }
    if (proxyMode === 'default') {
      return { proxy_url: '', use_default_proxy: true };
    }
    if (isEdit && existing?.has_proxy_auth && !replacingAuthProxy) {
      return { use_default_proxy: false };
    }
    return { proxy_url: customProxyInput.trim(), use_default_proxy: false };
  };

  const handleTest = async () => {
    setError('');
    setTestOutcome(null);
    setTesting(true);
    try {
      const proxyFields = resolveProxyFieldForSubmit();
      const res = await api.testMonitor({
        monitor_id: existing?.id,
        type,
        target: target.trim(),
        timeout_sec: timeoutSec,
        ...proxyFields,
        config: buildConfig(),
      });
      setTestOutcome(res.outcome);
    } catch (err) {
      setError(err instanceof Error ? err.message : t('monForm.probeFail'));
    } finally {
      setTesting(false);
    }
  };

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setSubmitting(true);
    try {
      const proxyFields = resolveProxyFieldForSubmit();
      const basePayload = {
        name: name.trim(),
        type,
        target: target.trim(),
        group_name: groupName.trim(),
        interval_sec: intervalSec,
        timeout_sec: timeoutSec,
        retry_count: retryCount,
        failure_threshold: failureThreshold,
        recovery_threshold: recoveryThreshold,
        ...proxyFields,
        config: buildConfig(),
      };
      if (isEdit && existing) {
        await api.updateMonitor(existing.id, basePayload);
      } else {
        await api.createMonitor({ ...basePayload, enabled: true });
      }
      onSaved();
      onClose();
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to save monitor');
    } finally {
      setSubmitting(false);
    }
  };

  const targetPlaceholder =
    type === 'http'
      ? 'https://console.internal:8443/health'
      : type === 'tcp'
        ? '198.51.100.5:3306 / db.example.internal:5432'
        : 'api.internal:6443';

  return (
    <Modal
      maxWidthClass="max-w-xl"
      onClose={onClose}
      icon={
        <div className="w-8 h-8 rounded-[6px] bg-[var(--pg-accent-soft)] border border-[var(--pg-accent-border)] text-[var(--pg-accent)] flex items-center justify-center">
          <Globe className="w-4 h-4" />
        </div>
      }
      title={isEdit ? t('monForm.titleEdit') : t('monForm.titleCreate')}
      subtitle={t('monForm.subtitle')}
      footerLeft={
        <Button
          variant="secondary"
          size="md"
          loading={testing}
          disabled={!target.trim()}
          icon={<Play className="w-3.5 h-3.5" />}
          onClick={handleTest}
        >
          {testing ? t('monForm.testing') : t('monForm.testConn')}
        </Button>
      }
      footerRight={
        <>
          <Button variant="ghost" size="md" onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button
            type="submit"
            form="monitor-form"
            variant="primary"
            size="md"
            loading={submitting}
            disabled={!name.trim() || !target.trim()}
          >
            {submitting ? t('common.saving') : isEdit ? t('common.saveChanges') : t('monForm.createBtn')}
          </Button>
        </>
      }
    >
      <form id="monitor-form" onSubmit={handleSubmit} className="p-5 space-y-4">
        {error && (
          <div className="rounded-[6px] bg-[var(--pg-danger-soft)] border border-[var(--pg-danger-border)] px-3.5 py-2.5 text-xs text-[var(--pg-danger)]">
            {error}
          </div>
        )}

        <div>
          <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
            {t('monForm.probeType')}
          </label>
          <div className="grid grid-cols-3 gap-2">
            {(
              [
                ['http', t('monForm.typeHttp'), Globe],
                ['tcp', t('monForm.typeTcp'), Network],
                ['tls', t('monForm.typeTls'), Lock],
              ] as const
            ).map(([k, label, Icon]) => (
              <button
                key={k}
                type="button"
                onClick={() => {
                  setType(k);
                  setTestOutcome(null);
                }}
                className={`h-8 flex items-center justify-center gap-1.5 px-3 rounded-[6px] border text-xs font-medium transition-colors duration-150 whitespace-nowrap ${
                  type === k
                    ? 'border-[var(--pg-accent-border)] bg-[var(--pg-accent-soft)] text-[var(--pg-accent)]'
                    : 'border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/50 text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)]'
                }`}
              >
                <Icon className="w-3.5 h-3.5" />
                {label}
              </button>
            ))}
          </div>
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3.5">
          <div>
            <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
              {t('monForm.name')}
            </label>
            <input
              type="text"
              required
              maxLength={80}
              placeholder={t('monForm.namePlaceholder')}
              value={name}
              onChange={(e) => setName(e.target.value)}
              className="pg-input w-full rounded-[6px] px-3 py-2 text-sm"
              autoFocus
            />
          </div>
          <div>
            <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
              {t('monForm.group')}
            </label>
            <input
              type="text"
              maxLength={60}
              placeholder={t('monForm.groupPlaceholder')}
              value={groupName}
              onChange={(e) => setGroupName(e.target.value)}
              className="pg-input w-full rounded-[6px] px-3 py-2 text-sm"
            />
          </div>
        </div>

        <div>
          <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
            {type === 'http' ? t('monForm.targetUrl') : t('monForm.targetAddr')}
          </label>
          <input
            type="text"
            required
            placeholder={targetPlaceholder}
            value={target}
            onChange={(e) => setTarget(e.target.value)}
            className="pg-input w-full rounded-[6px] px-3 py-2 text-sm font-mono"
          />
        </div>

        {/* Proxy Section */}
        <div className="rounded-xl border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/45 p-3.5 space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-xs font-medium text-[var(--pg-text)]">
              {t('monForm.networkProxy')}
            </span>
            <Segmented
              size="sm"
              value={proxyMode}
              onChange={setProxyMode}
              options={[
                { value: 'direct', label: t('monForm.proxyDirect') },
                { value: 'default', label: t('monForm.proxyDefault') },
                { value: 'custom', label: t('monForm.proxyCustom') },
              ]}
            />
          </div>

          {proxyMode === 'default' && (
            <div className="text-xs text-[var(--pg-text-secondary)]">
              {defaultProxyConfigured ? (
                <span>
                  {t('monForm.usesDefaultProxy')}{' '}
                  <code className="font-mono text-[var(--pg-info)]">{defaultProxyDisplay}</code>
                </span>
              ) : (
                <span className="text-[var(--pg-warn)]">{t('monForm.defaultProxyUnset')}</span>
              )}
            </div>
          )}

          {proxyMode === 'custom' && (
            <div className="space-y-1.5">
              {isEdit && existing?.has_proxy_auth && !replacingAuthProxy ? (
                <div className="flex items-center justify-between gap-2 rounded-[6px] border border-[var(--pg-border-subtle)] bg-[var(--pg-canvas)] px-3 py-2">
                  <div className="text-xs font-mono text-[var(--pg-text-secondary)] truncate">
                    {existing.proxy_display}{' '}
                    <span className="text-[11px] font-sans text-[var(--pg-ok)]">
                      ({t('common.credentialsSaved')})
                    </span>
                  </div>
                  <button
                    type="button"
                    onClick={() => {
                      setReplacingAuthProxy(true);
                      setCustomProxyInput('');
                    }}
                    className="text-xs text-[var(--pg-accent)] hover:text-[var(--pg-accent-hover)] shrink-0 whitespace-nowrap"
                  >
                    {t('common.replace')}
                  </button>
                </div>
              ) : (
                <div className="space-y-1">
                  <input
                    type="text"
                    placeholder="socks5h://host:1080 or socks5h://user:pass@host:1080 or http://host:8080"
                    value={customProxyInput}
                    onChange={(e) => setCustomProxyInput(e.target.value)}
                    className="pg-input w-full rounded-[6px] px-3 py-2 text-xs font-mono"
                  />
                  <div className="flex items-center justify-between text-[11px] text-[var(--pg-text-secondary)]">
                    <span>{t('monForm.socksHint')}</span>
                    {isEdit && existing?.has_proxy_auth && (
                      <button
                        type="button"
                        onClick={() => setReplacingAuthProxy(false)}
                        className="text-[var(--pg-accent)] hover:text-[var(--pg-accent-hover)] shrink-0 ml-2 whitespace-nowrap"
                      >
                        {t('common.keepSaved')}
                      </button>
                    )}
                  </div>
                </div>
              )}
            </div>
          )}
        </div>

        {type === 'http' && (
          <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                {t('monForm.method')}
              </label>
              <select
                value={method}
                onChange={(e) => setMethod(e.target.value as 'GET' | 'HEAD')}
                className="pg-input w-full rounded-[6px] px-3 py-2 text-xs"
              >
                <option value="GET">GET</option>
                <option value="HEAD">HEAD</option>
              </select>
            </div>
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                {t('monForm.expectedStatus')}
              </label>
              <input
                type="number"
                min={0}
                max={599}
                value={expectedStatus}
                onChange={(e) => setExpectedStatus(Number(e.target.value))}
                className="pg-input w-full rounded-[6px] px-3 py-2 text-xs tabular-nums"
              />
            </div>
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                {t('monForm.keyword')}
              </label>
              <input
                type="text"
                placeholder="ok"
                value={keyword}
                onChange={(e) => setKeyword(e.target.value)}
                className="pg-input w-full rounded-[6px] px-3 py-2 text-xs"
              />
            </div>
          </div>
        )}

        {showTLSOptions && (
          <div className="rounded-xl border border-[var(--pg-border-subtle)] p-3.5 space-y-3">
            <div className="flex items-center justify-between gap-3">
              <div>
                <div className="text-xs font-medium text-[var(--pg-text)]">{t('monForm.skipTls')}</div>
                <div className="text-[11px] text-[var(--pg-text-secondary)]">{t('monForm.skipTlsDesc')}</div>
              </div>
              <Switch
                checked={insecureSkipVerify}
                onChange={setInsecureSkipVerify}
                label={t('monForm.skipTls')}
              />
            </div>

            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 pt-1">
              <div>
                <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                  {t('monForm.certWarnDays')}
                </label>
                <input
                  type="number"
                  min={0}
                  max={365}
                  value={certWarnDays}
                  onChange={(e) => setCertWarnDays(Number(e.target.value))}
                  className="pg-input w-full h-8 rounded-[6px] px-3 text-xs tabular-nums"
                />
              </div>
              {type === 'tls' ? (
                <div>
                  <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                    {t('monForm.sni')}
                  </label>
                  <input
                    type="text"
                    placeholder={t('monForm.sniPlaceholder')}
                    value={tlsServerName}
                    onChange={(e) => setTlsServerName(e.target.value)}
                    className="pg-input w-full h-8 rounded-[6px] px-3 text-xs font-mono"
                  />
                </div>
              ) : (
                <div className="flex items-center justify-between rounded-[6px] border border-[var(--pg-border-subtle)] px-3 self-end h-8">
                  <span className="text-xs text-[var(--pg-text-secondary)]">
                    {t('monForm.followRedirects')}
                  </span>
                  <Switch
                    checked={followRedirects}
                    onChange={setFollowRedirects}
                    label={t('monForm.followRedirects')}
                  />
                </div>
              )}
            </div>
          </div>
        )}

        {/* Two comfortable rows instead of cramped 5-column row */}
        <div className="space-y-3">
          <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                {t('monForm.interval')}
              </label>
              <input
                type="number"
                min={10}
                max={3600}
                value={intervalSec}
                onChange={(e) => setIntervalSec(Number(e.target.value))}
                className="pg-input w-full h-8 rounded-[6px] px-3 text-xs tabular-nums"
              />
            </div>
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                {t('monForm.timeout')}
              </label>
              <input
                type="number"
                min={1}
                max={60}
                value={timeoutSec}
                onChange={(e) => setTimeoutSec(Number(e.target.value))}
                className="pg-input w-full h-8 rounded-[6px] px-3 text-xs tabular-nums"
              />
            </div>
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                {t('monForm.retries')}
              </label>
              <input
                type="number"
                min={0}
                max={3}
                value={retryCount}
                onChange={(e) => setRetryCount(Number(e.target.value))}
                className="pg-input w-full h-8 rounded-[6px] px-3 text-xs tabular-nums"
              />
            </div>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                {t('monForm.failThreshold')}
              </label>
              <input
                type="number"
                min={1}
                max={10}
                value={failureThreshold}
                onChange={(e) => setFailureThreshold(Number(e.target.value))}
                className="pg-input w-full h-8 rounded-[6px] px-3 text-xs tabular-nums"
              />
            </div>
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1">
                {t('monForm.recoverAfter')}
              </label>
              <input
                type="number"
                min={1}
                max={5}
                value={recoveryThreshold}
                onChange={(e) => setRecoveryThreshold(Number(e.target.value))}
                className="pg-input w-full h-8 rounded-[6px] px-3 text-xs tabular-nums"
              />
            </div>
          </div>
        </div>

        {testOutcome && (
          <div
            className={`rounded-xl border px-3.5 py-2.5 text-xs space-y-1 ${
              testOutcome.ok
                ? 'border-[var(--pg-ok-border)] bg-[var(--pg-ok-soft)] text-[var(--pg-ok)]'
                : 'border-[var(--pg-danger-border)] bg-[var(--pg-danger-soft)] text-[var(--pg-danger)]'
            }`}
          >
            <div className="flex items-center justify-between gap-2">
              <span className="flex items-center gap-1.5 font-medium">
                {testOutcome.ok ? (
                  <CheckCircle2 className="w-4 h-4 text-[var(--pg-ok)]" />
                ) : (
                  <XCircle className="w-4 h-4 text-[var(--pg-danger)]" />
                )}
                {testOutcome.ok ? t('monForm.probeOk') : t('monForm.probeFail')}
                {testOutcome.status_code ? ` · HTTP ${testOutcome.status_code}` : ''}
              </span>
              <span className="font-mono tabular-nums">{testOutcome.latency_ms} ms</span>
            </div>
            {testOutcome.error && (
              <div className="text-[11px] font-mono break-all">{testOutcome.error}</div>
            )}
            {testOutcome.has_tls && (
              <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-[11px] text-[var(--pg-text-secondary)] pt-1 border-t border-[var(--pg-border-subtle)]">
                <span className="flex items-center gap-1">
                  {!testOutcome.tls_verified && <ShieldAlert className="w-3.5 h-3.5 text-[var(--pg-warn)]" />}
                  TLS:{' '}
                  <strong className="text-[var(--pg-text)]">
                    {t('monForm.tlsDaysLeft', { days: testOutcome.tls_days_left ?? 0 })}
                  </strong>{' '}
                  ({testOutcome.tls_verified ? t('monDetail.verified') : t('monDetail.skipVerify')})
                </span>
                {testOutcome.tls_issuer && (
                  <span>
                    {t('monDetail.issuer')} {testOutcome.tls_issuer}
                  </span>
                )}
                {testOutcome.tls_subject && (
                  <span>
                    {t('monDetail.subject')} {testOutcome.tls_subject}
                  </span>
                )}
              </div>
            )}
          </div>
        )}
      </form>
    </Modal>
  );
}
