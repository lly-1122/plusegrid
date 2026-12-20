import React, { useState } from 'react';
import {
  Activity,
  Bell,
  FileBarChart2,
  FileText,
  Globe,
  LogOut,
  Moon,
  Plus,
  Router,
  Server,
  Settings,
  Sun,
} from 'lucide-react';
import { useI18n } from '../i18n';
import type { User } from '../types/monitor';
import { SettingsModal } from './SettingsModal';

export type NavTab = 'hosts' | 'network' | 'monitors' | 'logs' | 'incidents';

interface LayoutProps {
  user: User;
  version: string;
  activeTab: NavTab;
  onSelectTab: (tab: NavTab) => void;
  activeIncidentsCount: number;
  criticalIncidentsCount: number;
  theme: 'dark' | 'light';
  onToggleTheme: () => void;
  sseConnected: boolean;
  onExportReport: () => void;
  onPrimaryAction: () => void;
  primaryActionLabel: string;
  onLogout: () => void;
  hero?: { title: string; subtitle: string } | null;
  children: React.ReactNode;
}

export function Layout({
  user,
  version,
  activeTab,
  onSelectTab,
  activeIncidentsCount,
  criticalIncidentsCount,
  theme,
  onToggleTheme,
  sseConnected,
  onExportReport,
  onPrimaryAction,
  primaryActionLabel,
  onLogout,
  hero,
  children,
}: LayoutProps) {
  const { t, locale } = useI18n();
  const [showSettings, setShowSettings] = useState(false);
  const dateLabel = new Date().toLocaleDateString(locale, {
    year: 'numeric',
    month: 'long',
    day: 'numeric',
    weekday: 'long',
  });

  const navItems: {
    id: NavTab;
    label: string;
    icon: React.ComponentType<{ className?: string }>;
    badge?: string;
    alertCount?: number;
  }[] = [
    { id: 'hosts', label: t('nav.hosts'), icon: Server },
    { id: 'network', label: t('nav.network'), icon: Router },
    { id: 'monitors', label: t('nav.monitors'), icon: Globe },
    { id: 'logs', label: t('nav.logs'), icon: FileText, badge: 'P3' },
    { id: 'incidents', label: t('nav.incidents'), icon: Bell, alertCount: activeIncidentsCount },
  ];

  return (
    <div className="min-h-screen flex flex-col lg:flex-row bg-[var(--pg-canvas)] text-[var(--pg-text)]">
      {/* Sidebar */}
      <aside className="w-full lg:w-56 shrink-0 lg:sticky lg:top-0 lg:h-screen border-b lg:border-b-0 lg:border-r border-[var(--pg-border)] bg-[var(--pg-sidebar)] flex flex-col">
        <div className="h-14 shrink-0 px-4 flex items-center justify-between border-b border-[var(--pg-border-subtle)]">
          <button
            onClick={() => onSelectTab('hosts')}
            className="flex items-center gap-2.5 text-left group"
          >
            <div className="w-7 h-7 rounded-lg bg-[var(--pg-accent-soft)] border border-[var(--pg-accent-border)] flex items-center justify-center text-[var(--pg-accent)] transition-colors duration-150">
              <Activity className="w-4 h-4" />
            </div>
            <div>
              <div className="text-[13.5px] font-semibold tracking-tight leading-none text-[var(--pg-text)]">
                PulseGrid
              </div>
              <div className="text-[10px] text-[var(--pg-text-muted)] font-mono mt-1 tabular-nums">
                {version}
              </div>
            </div>
          </button>

          <div className="flex items-center gap-1 lg:hidden">
            <button
              onClick={onExportReport}
              title={t('layout.exportReport')}
              className="p-2 rounded-lg text-[var(--pg-text-secondary)] hover:bg-[var(--pg-surface-hover)] transition-colors duration-150"
            >
              <FileBarChart2 className="w-4 h-4" />
            </button>
            <button
              onClick={() => setShowSettings(true)}
              title={t('layout.settings')}
              className="p-2 rounded-lg text-[var(--pg-text-secondary)] hover:bg-[var(--pg-surface-hover)] transition-colors duration-150"
            >
              <Settings className="w-4 h-4" />
            </button>
            <button
              onClick={onToggleTheme}
              title={t('layout.toggleTheme')}
              className="p-2 rounded-lg text-[var(--pg-text-secondary)] hover:bg-[var(--pg-surface-hover)] transition-colors duration-150"
            >
              {theme === 'dark' ? <Sun className="w-4 h-4" /> : <Moon className="w-4 h-4" />}
            </button>
            <button
              onClick={onPrimaryAction}
              className="pg-btn-primary px-2.5 py-1.5 rounded-lg text-xs font-semibold flex items-center gap-1 whitespace-nowrap"
            >
              <Plus className="w-3.5 h-3.5" /> {t('layout.add')}
            </button>
          </div>
        </div>

        <nav className="px-2.5 py-3 flex lg:flex-col gap-0.5 overflow-x-auto lg:overflow-x-visible lg:overflow-y-auto lg:flex-1">
          {navItems.map((item) => {
            const Icon = item.icon;
            const active = activeTab === item.id;
            return (
              <button
                key={item.id}
                onClick={() => onSelectTab(item.id)}
                className={`relative flex items-center justify-between gap-2 px-3 py-2 rounded-[10px] border text-[13px] whitespace-nowrap transition-colors duration-150 ${
                  active
                    ? 'border-[var(--pg-border)] bg-[var(--pg-surface)] text-[var(--pg-text)] font-medium shadow-sm'
                    : 'border-transparent text-[var(--pg-text-secondary)] font-normal hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)]'
                }`}
              >
                <span className="flex items-center gap-2.5">
                  <Icon
                    className={`w-4 h-4 shrink-0 transition-colors duration-150 ${
                      active ? 'text-[var(--pg-accent)]' : 'text-[var(--pg-text-muted)]'
                    }`}
                  />
                  {item.label}
                </span>
                {item.badge && (
                  <span className="text-[10px] font-mono px-1.5 py-0.5 rounded bg-[var(--pg-surface)]/70 border border-[var(--pg-border-subtle)] text-[var(--pg-text-muted)]">
                    {item.badge}
                  </span>
                )}
                {item.alertCount !== undefined && item.alertCount > 0 && (
                  <span
                    className={`text-[10px] font-mono font-semibold px-1.5 py-0.5 rounded-full tabular-nums ${
                      criticalIncidentsCount > 0
                        ? 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)]'
                        : 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)]'
                    }`}
                  >
                    {item.alertCount > 99 ? '99+' : item.alertCount}
                  </span>
                )}
              </button>
            );
          })}
        </nav>

        <div className="hidden lg:block shrink-0 p-3 border-t border-[var(--pg-border-subtle)] space-y-2">
          <div className="flex items-center justify-between px-2 py-1 text-[11px]">
            <span className="text-[var(--pg-text-muted)]">{t('layout.stream')}</span>
            <span className={`font-medium whitespace-nowrap ${sseConnected ? 'text-[var(--pg-ok)]' : 'text-[var(--pg-warn)]'}`}>
              {sseConnected ? t('layout.live') : t('layout.polling')}
            </span>
          </div>
          <div className="flex items-center justify-between px-2 pt-2 border-t border-[var(--pg-border-subtle)]">
            <span className="text-xs font-medium text-[var(--pg-text-secondary)] truncate">
              {user.username}
            </span>
            <div className="flex items-center gap-0.5">
              <button
                onClick={() => setShowSettings(true)}
                title={t('layout.settings')}
                className="p-1.5 rounded-md text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface)]/70 transition-colors duration-150"
              >
                <Settings className="w-3.5 h-3.5" />
              </button>
              <button
                onClick={onLogout}
                title={t('layout.signOut')}
                className="p-1.5 rounded-md text-[var(--pg-text-muted)] hover:text-[var(--pg-danger)] hover:bg-[var(--pg-surface)]/70 transition-colors duration-150"
              >
                <LogOut className="w-3.5 h-3.5" />
              </button>
            </div>
          </div>
        </div>
      </aside>

      {/* Main Content */}
      <div className="flex-1 min-w-0 flex flex-col">
        <header className="hidden lg:flex h-14 px-8 items-center justify-between border-b border-[var(--pg-border)] bg-[var(--pg-sidebar)]/80 backdrop-blur-md sticky top-0 z-20">
          <div className="text-xs text-[var(--pg-text-muted)]">{t('app.tagline')}</div>
          <div className="flex items-center gap-1.5">
            <button
              onClick={onExportReport}
              title={t('layout.exportReport')}
              className="px-2.5 py-1.5 rounded-lg text-xs font-medium text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface)] flex items-center gap-1.5 transition-colors duration-150 whitespace-nowrap"
            >
              <FileBarChart2 className="w-3.5 h-3.5" /> {t('layout.exportReport')}
            </button>
            <button
              onClick={() => setShowSettings(true)}
              title={t('layout.settings')}
              className="px-2.5 py-1.5 rounded-lg text-xs font-medium text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface)] flex items-center gap-1.5 transition-colors duration-150 whitespace-nowrap"
            >
              <Settings className="w-3.5 h-3.5" /> {t('layout.settings')}
            </button>
            <button
              onClick={onToggleTheme}
              title={t('layout.toggleTheme')}
              className="px-2.5 py-1.5 rounded-lg text-xs font-medium text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface)] flex items-center gap-1.5 transition-colors duration-150 whitespace-nowrap"
            >
              {theme === 'dark' ? (
                <>
                  <Sun className="w-3.5 h-3.5" /> {t('layout.light')}
                </>
              ) : (
                <>
                  <Moon className="w-3.5 h-3.5" /> {t('layout.dark')}
                </>
              )}
            </button>
            <div className="w-px h-4 bg-[var(--pg-border)] mx-1" />
            <button
              onClick={onPrimaryAction}
              className="pg-btn-primary px-3.5 py-1.5 rounded-[10px] text-xs font-semibold flex items-center gap-1.5 whitespace-nowrap"
            >
              <Plus className="w-3.5 h-3.5" /> {primaryActionLabel}
            </button>
          </div>
        </header>

        <main className="flex-1 px-4 sm:px-6 lg:px-7 py-5 sm:py-6 max-w-[1440px] w-full mx-auto">
          {hero && (
            <header className="mb-5 flex items-end justify-between gap-4">
              <div>
                <div className="text-[12px] text-[var(--pg-text-muted)] tabular-nums">{dateLabel}</div>
                <h1 className="mt-1 text-[28px] leading-tight font-semibold tracking-tight text-[var(--pg-text)]">
                  {hero.title}
                </h1>
                <p className="mt-1.5 text-[13px] text-[var(--pg-text-secondary)]">{hero.subtitle}</p>
              </div>
            </header>
          )}
          {children}
        </main>
      </div>

      {showSettings && (
        <SettingsModal
          theme={theme}
          onToggleTheme={onToggleTheme}
          onClose={() => setShowSettings(false)}
        />
      )}
    </div>
  );
}
