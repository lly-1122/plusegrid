import React, { useEffect, useState } from 'react';
import { Bell, Check, Globe, KeyRound, Moon, Settings, Sparkles, Sun } from 'lucide-react';
import { api } from '../api/client';
import { useI18n, type Locale } from '../i18n';
import type { MotionMode } from '../pages/LoginPage';
import { Button, Modal, Segmented, UnderlineTabs } from './ui';

interface SettingsModalProps {
  theme: 'dark' | 'light';
  onToggleTheme: () => void;
  motionMode: MotionMode;
  onChangeMotionMode: (next: MotionMode) => void;
  onClose: () => void;
}

export function SettingsModal({
  theme,
  onToggleTheme,
  motionMode,
  onChangeMotionMode,
  onClose,
}: SettingsModalProps) {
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
    if (loadingSettings || savingNotifyLang || lang === notifyLang) return;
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

  const handleThemeSelect = (nextTheme: 'dark' | 'light') => {
    if (nextTheme !== theme) {
      onToggleTheme();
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
    <Modal
      maxWidthClass="max-w-md"
      onClose={onClose}
      icon={
        <div className="w-8 h-8 rounded-[6px] bg-[var(--pg-accent-soft)] border border-[var(--pg-accent-border)] text-[var(--pg-accent)] flex items-center justify-center">
          <Settings className="w-4 h-4" />
        </div>
      }
      title={t('settings.title')}
      subtitle={t('settings.subtitle')}
      footerRight={
        tab === 'general' ? (
          <Button variant="secondary" size="md" onClick={onClose}>
            {t('common.done')}
          </Button>
        ) : (
          <>
            <Button variant="ghost" size="md" onClick={onClose}>
              {t('common.cancel')}
            </Button>
            <Button
              type="submit"
              form="settings-password-form"
              variant="primary"
              size="md"
              loading={savingPass}
            >
              {savingPass ? t('settings.updating') : t('settings.updatePassword')}
            </Button>
          </>
        )
      }
    >
      {/* Gliding Sub-tabs */}
      <div className="px-5 pt-2">
        <UnderlineTabs
          value={tab}
          onChange={setTab}
          items={[
            {
              id: 'general',
              label: t('settings.tab.general'),
              icon: <Globe className="w-3.5 h-3.5" />,
            },
            {
              id: 'security',
              label: t('settings.tab.security'),
              icon: <KeyRound className="w-3.5 h-3.5" />,
            },
          ]}
        />
      </div>

      <div className="p-5">
        {tab === 'general' ? (
          <div className="space-y-3.5">
            {/* UI Language */}
            <div className="rounded-xl border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/45 p-3.5 space-y-2.5">
              <div>
                <div className="text-xs font-medium text-[var(--pg-text)]">
                  {t('settings.uiLanguage')}
                </div>
                <div className="text-[11px] text-[var(--pg-text-muted)] mt-0.5">
                  {t('settings.uiLanguageDesc')}
                </div>
              </div>
              <Segmented
                fullWidth
                size="md"
                value={locale}
                onChange={setLocale}
                options={[
                  { value: 'zh-CN', label: '简体中文' },
                  { value: 'en-US', label: 'English' },
                ]}
              />
            </div>

            {/* Alert Notification Language */}
            <div className="rounded-xl border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/45 p-3.5 space-y-2.5">
              <div>
                <div className="text-xs font-medium text-[var(--pg-text)] flex items-center gap-1.5">
                  <Bell className="w-3.5 h-3.5 text-[var(--pg-accent)]" />
                  {t('settings.notifyLang')}
                </div>
                <div className="text-[11px] text-[var(--pg-text-muted)] mt-0.5">
                  {t('settings.notifyLangDesc')}
                </div>
              </div>
              <div className={loadingSettings || savingNotifyLang ? 'opacity-50 pointer-events-none' : ''}>
                <Segmented
                  fullWidth
                  size="md"
                  value={notifyLang}
                  onChange={handleNotifyLangChange}
                  options={[
                    { value: 'zh-CN', label: '简体中文' },
                    { value: 'en-US', label: 'English' },
                  ]}
                />
              </div>
              {notifySaved && (
                <div className="text-[11px] text-[var(--pg-ok)] flex items-center gap-1 font-medium">
                  <Check className="w-3 h-3" /> {t('settings.notifyLangSaved')}
                </div>
              )}
              {notifyErr && <div className="text-[11px] text-[var(--pg-danger)]">{notifyErr}</div>}
            </div>

            {/* Appearance — Dark / Light */}
            <div className="rounded-xl border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/45 p-3.5 space-y-2.5">
              <div>
                <div className="text-xs font-medium text-[var(--pg-text)]">
                  {t('settings.appearance')}
                </div>
                <div className="text-[11px] text-[var(--pg-text-muted)] mt-0.5">
                  {t('settings.appearanceDesc')}
                </div>
              </div>
              <Segmented
                fullWidth
                size="md"
                value={theme}
                onChange={handleThemeSelect}
                options={[
                  {
                    value: 'dark',
                    label: (
                      <>
                        <Moon className="w-3.5 h-3.5" />
                        {t('layout.dark')}
                      </>
                    ),
                  },
                  {
                    value: 'light',
                    label: (
                      <>
                        <Sun className="w-3.5 h-3.5" />
                        {t('layout.light')}
                      </>
                    ),
                  },
                ]}
              />
            </div>

            {/* Dynamic Particle & Ambient Motion */}
            <div className="rounded-xl border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/45 p-3.5 space-y-2.5">
              <div>
                <div className="text-xs font-medium text-[var(--pg-text)] flex items-center gap-1.5">
                  <Sparkles className="w-3.5 h-3.5 text-[var(--pg-accent)]" />
                  {t('settings.motion')}
                </div>
                <div className="text-[11px] text-[var(--pg-text-muted)] mt-0.5">
                  {t('settings.motionDesc')}
                </div>
              </div>
              <Segmented
                fullWidth
                size="md"
                value={motionMode}
                onChange={onChangeMotionMode}
                options={[
                  { value: 'full', label: t('settings.motion.full') },
                  { value: 'login', label: t('settings.motion.login') },
                  { value: 'off', label: t('settings.motion.off') },
                ]}
              />
            </div>
          </div>
        ) : (
          <form id="settings-password-form" onSubmit={handlePasswordSubmit} className="space-y-3.5">
            {passErr && (
              <div className="text-xs text-[var(--pg-danger)] bg-[var(--pg-danger-soft)] border border-[var(--pg-danger-border)] rounded-[6px] px-3 py-2">
                {passErr}
              </div>
            )}
            {passOk && (
              <div className="text-xs text-[var(--pg-ok)] bg-[var(--pg-ok-soft)] border border-[var(--pg-ok-border)] rounded-[6px] px-3 py-2">
                {t('settings.passwordUpdated')}
              </div>
            )}
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                {t('settings.currentPassword')}
              </label>
              <input
                type="password"
                required
                value={cur}
                onChange={(e) => setCur(e.target.value)}
                className="pg-input w-full rounded-[6px] px-3 py-2 text-sm"
              />
            </div>
            <div>
              <label className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5">
                {t('settings.newPassword')}
              </label>
              <input
                type="password"
                required
                minLength={8}
                value={next}
                onChange={(e) => setNext(e.target.value)}
                className="pg-input w-full rounded-[6px] px-3 py-2 text-sm"
              />
            </div>
          </form>
        )}
      </div>
    </Modal>
  );
}
