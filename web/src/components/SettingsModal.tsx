import React, { useEffect, useState } from 'react';
import { Bell, Check, Globe, KeyRound, Moon, Settings, Sun, X } from 'lucide-react';
import { api } from '../api/client';
import { useI18n, type Locale } from '../i18n';

interface SettingsModalProps {
  theme: 'dark' | 'light';
  onToggleTheme: () => void;
  onClose: () => void;
}

export function SettingsModal({ theme, onToggleTheme, onClose }: SettingsModalProps) {
  const { locale, setLocale, t } = useI18n();
  const [tab, setTab] = useState<'general' | 'security'>('general');

  // Notification language (persisted in SQLite via /api/v1/settings)
  const [notifyLang, setNotifyLang] = useState<Locale>('zh-CN');
  const [loadingSettings, setLoadingSettings] = useState(true);
  const [savingNotifyLang, setSavingNotifyLang] = useState(false);
  const [notifySaved, setNotifySaved] = useState(false);
  const [notifyErr, setNotifyErr] = useState('');

  // Change password
  const [cur, setCur] = useState('');
  const [next, setNext] = useState('');
  const [savingPass, setSavingPass] = useState(false);
  const [passErr, setPassErr] = useState('');
  const [passOk, setPassOk] = useState(false);

  useEffect(() => {
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') onClose();
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [onClose]);

  useEffect(() => {
    let active = true;
    api
      .getSettings()
      .then((res) => {
        if (active && (res.notify_lang === 'zh-CN' || res.notify_lang === 'en-US')) {
          setNotifyLang(res.notify_lang);
        }
      })
      .catch(() => {
        // ignore
      })
      .finally(() => {
        if (active) setLoadingSettings(false);
      });
    return () => {
      active = false;
    };
  }, []);

  const handleNotifyLangChange = async (lang: Locale) => {
    setNotifyLang(lang);
    setNotifyErr('');
    setNotifySaved(false);
    setSavingNotifyLang(true);
    try {
      const res = await api.updateSettings({ notify_lang: lang });
      setNotifyLang(res.notify_lang);
      setNotifySaved(true);
      window.setTimeout(() => setNotifySaved(false), 2000);
    } catch (err) {
      setNotifyErr(err instanceof Error ? err.message : 'Failed to update');
    } finally {
      setSavingNotifyLang(false);
    }
  };

  const handlePasswordSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setPassErr('');
    setPassOk(false);
    setSavingPass(true);
    try {
      await api.changePassword(cur, next);
      setPassOk(true);
      setCur('');
      setNext('');
    } catch (e) {
      setPassErr(e instanceof Error ? e.message : t('settings.passwordFailed'));
    } finally {
      setSavingPass(false);
    }
  };

  return (
    <div
      onClick={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
      className="fixed inset-0 z-50 flex items-center justify-center bg-[var(--pg-scrim)] backdrop-blur-xs p-4"
    >
      <div className="pg-card w-full max-w-md rounded-2xl shadow-2xl overflow-hidden">
        <div className="flex items-center justify-between px-5 py-4 border-b border-[var(--pg-border)]">
          <div className="flex items-center gap-2.5">
            <div className="w-8 h-8 rounded-lg bg-[var(--pg-accent-soft)] text-[var(--pg-accent)] flex items-center justify-center">
              <Settings className="w-4 h-4" />
            </div>
            <div>
              <h2 className="text-sm font-semibold text-[var(--pg-text)]">{t('settings.title')}</h2>
              <p className="text-[11px] text-[var(--pg-text-muted)]">{t('settings.subtitle')}</p>
            </div>
          </div>
          <button
            onClick={onClose}
            className="p-1.5 rounded-lg text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)]"
          >
            <X className="w-4 h-4" />
          </button>
        </div>

        {/* Sub-tabs */}
        <div className="px-5 pt-3 border-b border-[var(--pg-border)] flex items-center gap-1">
          {(
            [
              ['general', t('settings.tab.general'), Globe],
              ['security', t('settings.tab.security'), KeyRound],
            ] as const
          ).map(([id, label, Icon]) => (
            <button
              key={id}
              type="button"
              onClick={() => setTab(id)}
              className={`px-3 py-2 text-xs font-medium border-b-2 -mb-px flex items-center gap-1.5 transition-colors whitespace-nowrap ${
                tab === id
                  ? 'border-[var(--pg-accent)] text-[var(--pg-accent)]'
                  : 'border-transparent text-[var(--pg-text-muted)] hover:text-[var(--pg-text)]'
              }`}
            >
              <Icon className="w-3.5 h-3.5" />
              {label}
            </button>
          ))}
        </div>

        <div className="p-5">
          {tab === 'general' ? (
            <div className="space-y-4">
              {/* UI Language */}
              <div className="rounded-xl border border-[var(--pg-border)] bg-[var(--pg-surface-elevated)]/50 p-3.5 space-y-2.5">
                <div className="flex items-center justify-between gap-3">
                  <div>
                    <div className="text-xs font-medium text-[var(--pg-text)]">
                      {t('settings.uiLanguage')}
                    </div>
                    <div className="text-[11px] text-[var(--pg-text-muted)] mt-0.5">
                      {t('settings.uiLanguageDesc')}
                    </div>
                  </div>
                </div>
                <div className="grid grid-cols-2 gap-1.5 rounded-lg border border-[var(--pg-border)] bg-[var(--pg-canvas)] p-1 text-xs">
                  {(
                    [
                      ['zh-CN', '简体中文'],
                      ['en-US', 'English'],
                    ] as const
                  ).map(([val, label]) => (
                    <button
                      key={val}
                      type="button"
                      onClick={() => setLocale(val)}
                      className={`py-1.5 rounded-md font-medium transition-colors duration-150 whitespace-nowrap ${
                        locale === val
                          ? 'bg-[var(--pg-surface)] text-[var(--pg-text)] border border-[var(--pg-border-strong)] shadow-xs'
                          : 'text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] border border-transparent'
                      }`}
                    >
                      {label}
                    </button>
                  ))}
                </div>
              </div>

              {/* Alert Notification Language */}
              <div className="rounded-xl border border-[var(--pg-border)] bg-[var(--pg-surface-elevated)]/50 p-3.5 space-y-2.5">
                <div className="flex items-start justify-between gap-2">
                  <div>
                    <div className="text-xs font-medium text-[var(--pg-text)] flex items-center gap-1.5">
                      <Bell className="w-3.5 h-3.5 text-[var(--pg-accent)]" />
                      {t('settings.notifyLang')}
                    </div>
                    <div className="text-[11px] text-[var(--pg-text-muted)] mt-0.5">
                      {t('settings.notifyLangDesc')}
                    </div>
                  </div>
                </div>
                <div className="grid grid-cols-2 gap-1.5 rounded-lg border border-[var(--pg-border)] bg-[var(--pg-canvas)] p-1 text-xs">
                  {(
                    [
                      ['zh-CN', '简体中文'],
                      ['en-US', 'English'],
                    ] as const
                  ).map(([val, label]) => (
                    <button
                      key={val}
                      type="button"
                      disabled={loadingSettings || savingNotifyLang}
                      onClick={() => handleNotifyLangChange(val)}
                      className={`py-1.5 rounded-md font-medium transition-colors duration-150 whitespace-nowrap disabled:opacity-50 ${
                        notifyLang === val
                          ? 'bg-[var(--pg-surface)] text-[var(--pg-text)] border border-[var(--pg-border-strong)] shadow-xs'
                          : 'text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] border border-transparent'
                      }`}
                    >
                      {label}
                    </button>
                  ))}
                </div>
                {notifySaved && (
                  <div className="text-[11px] text-[var(--pg-ok)] flex items-center gap-1 font-medium">
                    <Check className="w-3 h-3" /> {t('settings.notifyLangSaved')}
                  </div>
                )}
                {notifyErr && <div className="text-[11px] text-[var(--pg-danger)]">{notifyErr}</div>}
              </div>

              {/* Appearance */}
              <div className="rounded-xl border border-[var(--pg-border)] bg-[var(--pg-surface-elevated)]/50 p-3.5 flex items-center justify-between gap-3">
                <div>
                  <div className="text-xs font-medium text-[var(--pg-text)]">
                    {t('settings.appearance')}
                  </div>
                  <div className="text-[11px] text-[var(--pg-text-muted)] mt-0.5">
                    {t('settings.appearanceDesc')}
                  </div>
                </div>
                <button
                  type="button"
                  onClick={onToggleTheme}
                  className="px-3 py-1.5 rounded-lg border border-[var(--pg-border-strong)] bg-[var(--pg-canvas)] text-xs font-medium text-[var(--pg-text)] flex items-center gap-1.5 whitespace-nowrap shrink-0"
                >
                  {theme === 'dark' ? (
                    <>
                      <Moon className="w-3.5 h-3.5" /> {t('layout.dark')}
                    </>
                  ) : (
                    <>
                      <Sun className="w-3.5 h-3.5" /> {t('layout.light')}
                    </>
                  )}
                </button>
              </div>
            </div>
          ) : (
            <form onSubmit={handlePasswordSubmit} className="space-y-3.5">
              {passErr && (
                <div className="text-xs text-[var(--pg-danger)] bg-[var(--pg-danger-soft)] border border-[var(--pg-danger-border)] rounded-lg px-3 py-2">
                  {passErr}
                </div>
              )}
              {passOk && (
                <div className="text-xs text-[var(--pg-ok)] bg-[var(--pg-ok-soft)] border border-[var(--pg-ok-border)] rounded-lg px-3 py-2">
                  {t('settings.passwordUpdated')}
                </div>
              )}
              <div>
                <label className="block text-xs text-[var(--pg-text-secondary)] mb-1">
                  {t('settings.currentPassword')}
                </label>
                <input
                  type="password"
                  required
                  value={cur}
                  onChange={(e) => setCur(e.target.value)}
                  className="pg-input w-full rounded-lg px-3 py-2 text-sm"
                />
              </div>
              <div>
                <label className="block text-xs text-[var(--pg-text-secondary)] mb-1">
                  {t('settings.newPassword')}
                </label>
                <input
                  type="password"
                  required
                  minLength={8}
                  value={next}
                  onChange={(e) => setNext(e.target.value)}
                  className="pg-input w-full rounded-lg px-3 py-2 text-sm"
                />
              </div>
              <div className="flex justify-end gap-2 pt-2">
                <button
                  type="button"
                  onClick={onClose}
                  className="px-3 py-1.5 text-xs text-[var(--pg-text-secondary)]"
                >
                  {t('common.cancel')}
                </button>
                <button
                  type="submit"
                  disabled={savingPass}
                  className="pg-btn-primary px-4 py-1.5 rounded-lg text-xs font-semibold whitespace-nowrap disabled:opacity-50"
                >
                  {savingPass ? t('settings.updating') : t('settings.updatePassword')}
                </button>
              </div>
            </form>
          )}
        </div>
      </div>
    </div>
  );
}
