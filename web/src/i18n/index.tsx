import React, { createContext, useCallback, useContext, useEffect, useMemo, useState } from 'react';
import { en, type MessageKey } from './en';
import { zh } from './zh';

export type Locale = 'zh-CN' | 'en-US';

const STORAGE_KEY = 'pg_locale';
const DICTIONARIES: Record<Locale, Record<MessageKey, string>> = {
  'zh-CN': zh,
  'en-US': en,
};

function detectInitialLocale(): Locale {
  try {
    const saved = localStorage.getItem(STORAGE_KEY);
    if (saved === 'zh-CN' || saved === 'en-US') return saved;
  } catch {
    // ignore storage errors
  }
  if (typeof navigator !== 'undefined' && navigator.language) {
    return navigator.language.toLowerCase().startsWith('en') ? 'en-US' : 'zh-CN';
  }
  return 'zh-CN';
}

interface I18nContextValue {
  locale: Locale;
  setLocale: (next: Locale) => void;
  t: (key: MessageKey, vars?: Record<string, string | number>) => string;
  formatRelativeTime: (tsSec: number) => string;
  formatDurationSec: (sec: number) => string;
  formatUptime: (sec: number) => string;
  statusLabel: (status: string) => string;
  severityLabel: (sev: string) => string;
  entityTypeLabel: (et: string) => string;
  ruleTypeLabel: (rt: string) => string;
  eventTypeLabel: (ev: string) => string;
  resolveReasonLabel: (reason?: string) => string;
}

const I18nContext = createContext<I18nContextValue | null>(null);

export function I18nProvider({ children }: { children: React.ReactNode }) {
  const [locale, setLocaleState] = useState<Locale>(detectInitialLocale);

  const setLocale = useCallback((next: Locale) => {
    setLocaleState(next);
    try {
      localStorage.setItem(STORAGE_KEY, next);
    } catch {
      // ignore storage errors
    }
  }, []);

  useEffect(() => {
    document.documentElement.lang = locale;
    document.title = DICTIONARIES[locale]['app.title'];
  }, [locale]);

  const t = useCallback(
    (key: MessageKey, vars?: Record<string, string | number>): string => {
      let text = DICTIONARIES[locale][key] ?? en[key] ?? key;
      if (vars) {
        for (const [k, v] of Object.entries(vars)) {
          text = text.replaceAll(`{${k}}`, String(v));
        }
      }
      return text;
    },
    [locale],
  );

  const formatRelativeTime = useCallback(
    (tsSec: number): string => {
      if (!tsSec || tsSec <= 0) return t('common.never');
      const diff = Math.max(0, Math.floor(Date.now() / 1000) - tsSec);
      if (diff < 5) return t('common.justNow');
      if (diff < 60) return t('common.secAgo', { n: diff });
      if (diff < 3600) return t('common.minAgo', { n: Math.floor(diff / 60) });
      if (diff < 86400) return t('common.hourAgo', { n: Math.floor(diff / 3600) });
      return t('common.dayAgo', { n: Math.floor(diff / 86400) });
    },
    [t],
  );

  const formatDurationSec = useCallback(
    (sec: number): string => {
      const isZh = locale === 'zh-CN';
      if (!Number.isFinite(sec) || sec <= 0) return isZh ? '0秒' : '0s';
      const s = Math.floor(sec);
      const d = Math.floor(s / 86400);
      const h = Math.floor((s % 86400) / 3600);
      const m = Math.floor((s % 3600) / 60);
      const rem = s % 60;
      if (isZh) {
        if (d > 0) return `${d}天${h > 0 ? `${h}小时` : ''}`;
        if (h > 0) return `${h}小时${m > 0 ? `${m}分` : ''}`;
        if (m > 0) return `${m}分${rem > 0 ? `${rem}秒` : ''}`;
        return `${rem}秒`;
      }
      if (d > 0) return `${d}d ${h}h`;
      if (h > 0) return `${h}h ${m}m`;
      if (m > 0) return `${m}m ${rem}s`;
      return `${rem}s`;
    },
    [locale],
  );

  const formatUptime = useCallback(
    (sec: number): string => {
      if (!sec || sec <= 0) return '—';
      const isZh = locale === 'zh-CN';
      const days = Math.floor(sec / 86400);
      const hours = Math.floor((sec % 86400) / 3600);
      const mins = Math.floor((sec % 3600) / 60);
      if (isZh) {
        if (days > 0) return `${days}天 ${hours}小时`;
        if (hours > 0) return `${hours}小时 ${mins}分`;
        return `${mins}分钟`;
      }
      if (days > 0) return `${days}d ${hours}h`;
      if (hours > 0) return `${hours}h ${mins}m`;
      return `${mins}m`;
    },
    [locale],
  );

  const statusLabel = useCallback(
    (status: string): string => {
      const key = `status.${status.toLowerCase()}` as MessageKey;
      return key in en ? t(key) : status;
    },
    [t],
  );

  const severityLabel = useCallback(
    (sev: string): string => {
      const key = `severity.${sev.toLowerCase()}` as MessageKey;
      return key in en ? t(key) : sev;
    },
    [t],
  );

  const entityTypeLabel = useCallback(
    (et: string): string => {
      const key = `entity.${et.toLowerCase()}` as MessageKey;
      return key in en ? t(key) : et;
    },
    [t],
  );

  const ruleTypeLabel = useCallback(
    (rt: string): string => {
      const key = `ruleType.${rt}` as MessageKey;
      return key in en ? t(key) : rt;
    },
    [t],
  );

  const eventTypeLabel = useCallback(
    (ev: string): string => {
      const key = `event.${ev}` as MessageKey;
      return key in en ? t(key) : ev.replace('_', ' ');
    },
    [t],
  );

  const resolveReasonLabel = useCallback(
    (reason?: string): string => {
      if (reason === 'manual') return t('resolve.manual');
      return t('resolve.auto');
    },
    [t],
  );

  const value = useMemo<I18nContextValue>(
    () => ({
      locale,
      setLocale,
      t,
      formatRelativeTime,
      formatDurationSec,
      formatUptime,
      statusLabel,
      severityLabel,
      entityTypeLabel,
      ruleTypeLabel,
      eventTypeLabel,
      resolveReasonLabel,
    }),
    [
      locale,
      setLocale,
      t,
      formatRelativeTime,
      formatDurationSec,
      formatUptime,
      statusLabel,
      severityLabel,
      entityTypeLabel,
      ruleTypeLabel,
      eventTypeLabel,
      resolveReasonLabel,
    ],
  );

  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

export function useI18n(): I18nContextValue {
  const ctx = useContext(I18nContext);
  if (!ctx) {
    throw new Error('useI18n must be used within I18nProvider');
  }
  return ctx;
}
