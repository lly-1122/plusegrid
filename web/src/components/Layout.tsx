import React, { useCallback, useEffect, useRef, useState } from 'react';
import {
  Activity,
  Bell,
  ChevronDown,
  ChevronRight,
  ChevronsUpDown,
  FileBarChart2,
  FileText,
  Globe,
  Languages,
  LayoutDashboard,
  LogOut,
  Moon,
  PanelLeftClose,
  PanelLeftOpen,
  Plus,
  Router,
  Server,
  Settings,
  Sun,
} from 'lucide-react';
import { useI18n } from '../i18n';
import type { User } from '../types/monitor';
import { SettingsModal } from './SettingsModal';

export type NavTab = 'overview' | 'hosts' | 'network' | 'monitors' | 'logs' | 'incidents';

export interface NavCategoryCount {
  total: number;
  problem: number;
  critical?: boolean;
}

export interface BreadcrumbItem {
  label: string;
  onClick?: () => void;
}

export interface AddMenuItem {
  id: string;
  label: string;
  desc: string;
  icon: 'host' | 'network' | 'monitor';
  onClick: () => void;
}

export type PrimaryAction =
  | null
  | { type: 'single'; label: string; onClick: () => void }
  | { type: 'menu'; label: string; items: AddMenuItem[] };

interface LayoutProps {
  user: User;
  version: string;
  activeTab: NavTab;
  onSelectTab: (tab: NavTab) => void;
  showLogsTab: boolean;
  navCounts: {
    hosts: NavCategoryCount;
    network: NavCategoryCount;
    monitors: NavCategoryCount;
  };
  activeIncidentsCount: number;
  criticalIncidentsCount: number;
  theme: 'dark' | 'light';
  onToggleTheme: () => void;
  sseConnected: boolean;
  breadcrumbs: BreadcrumbItem[];
  onExportReport: () => void;
  primaryAction: PrimaryAction;
  onLogout: () => void;
  hero?: { title: string; subtitle: string } | null;
  children: React.ReactNode;
}

const SIDEBAR_COLLAPSED_KEY = 'pg_sidebar_collapsed';

function isEditableTarget(el: EventTarget | null): boolean {
  if (!(el instanceof HTMLElement)) return false;
  const tag = el.tagName;
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || el.isContentEditable;
}

function AddItemIcon({ kind }: { kind: AddMenuItem['icon'] }) {
  if (kind === 'network') return <Router className="w-4 h-4 text-[var(--pg-accent)] shrink-0" />;
  if (kind === 'monitor') return <Globe className="w-4 h-4 text-[var(--pg-accent)] shrink-0" />;
  return <Server className="w-4 h-4 text-[var(--pg-accent)] shrink-0" />;
}

export function Layout({
  user,
  version,
  activeTab,
  onSelectTab,
  showLogsTab,
  navCounts,
  activeIncidentsCount,
  criticalIncidentsCount,
  theme,
  onToggleTheme,
  sseConnected,
  breadcrumbs,
  onExportReport,
  primaryAction,
  onLogout,
  hero,
  children,
}: LayoutProps) {
  const { t, locale, setLocale } = useI18n();
  const [showSettings, setShowSettings] = useState(false);
  const [userMenuOpen, setUserMenuOpen] = useState(false);
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);
  const [addMenuOpen, setAddMenuOpen] = useState(false);
  const [collapsed, setCollapsed] = useState<boolean>(() => {
    try {
      return localStorage.getItem(SIDEBAR_COLLAPSED_KEY) === '1';
    } catch {
      return false;
    }
  });

  const isMac =
    typeof navigator !== 'undefined' && /Mac|iPhone|iPad|iPod/i.test(navigator.platform || navigator.userAgent);

  const toggleCollapsed = useCallback(() => {
    setCollapsed((prev) => {
      const next = !prev;
      try {
        localStorage.setItem(SIDEBAR_COLLAPSED_KEY, next ? '1' : '0');
      } catch {
        // ignore storage errors
      }
      return next;
    });
  }, []);

  const userMenuRef = useRef<HTMLDivElement>(null);
  const mobileMenuRef = useRef<HTMLDivElement>(null);
  const addMenuRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    const onPointerDown = (e: MouseEvent) => {
      const target = e.target as Node;
      if (userMenuOpen && userMenuRef.current && !userMenuRef.current.contains(target)) {
        setUserMenuOpen(false);
      }
      if (mobileMenuOpen && mobileMenuRef.current && !mobileMenuRef.current.contains(target)) {
        setMobileMenuOpen(false);
      }
      if (addMenuOpen && addMenuRef.current && !addMenuRef.current.contains(target)) {
        setAddMenuOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setUserMenuOpen(false);
        setMobileMenuOpen(false);
        setAddMenuOpen(false);
        return;
      }
      // Cloudflare-style Ctrl+B / Cmd+B sidebar collapse toggle
      if (
        (e.ctrlKey || e.metaKey) &&
        !e.shiftKey &&
        !e.altKey &&
        e.key.toLowerCase() === 'b' &&
        !isEditableTarget(e.target)
      ) {
        e.preventDefault();
        toggleCollapsed();
      }
    };
    document.addEventListener('mousedown', onPointerDown);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onPointerDown);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [userMenuOpen, mobileMenuOpen, addMenuOpen, toggleCollapsed]);

  type NavItemDef = {
    id: NavTab;
    label: string;
    icon: React.ComponentType<{ className?: string }>;
    count?: NavCategoryCount;
    alertCount?: number;
  };

  const monitoringItems: NavItemDef[] = [
    { id: 'hosts', label: t('nav.hosts'), icon: Server, count: navCounts.hosts },
    { id: 'network', label: t('nav.network'), icon: Router, count: navCounts.network },
    { id: 'monitors', label: t('nav.monitors'), icon: Globe, count: navCounts.monitors },
    ...(showLogsTab ? [{ id: 'logs' as NavTab, label: t('nav.logs'), icon: FileText }] : []),
  ];

  const alertingItems: NavItemDef[] = [
    { id: 'incidents', label: t('nav.incidents'), icon: Bell, alertCount: activeIncidentsCount },
  ];

  const renderNavButton = (item: NavItemDef) => {
    const Icon = item.icon;
    const active = activeTab === item.id;
    const count = item.count;
    const hasProblem = Boolean(count && count.problem > 0);
    const hasAlerts = item.alertCount !== undefined && item.alertCount > 0;
    const dotTone = hasAlerts
      ? criticalIncidentsCount > 0
        ? 'bg-[var(--pg-danger-solid)]'
        : 'bg-[var(--pg-warn-solid)]'
      : hasProblem
        ? count?.critical
          ? 'bg-[var(--pg-danger-solid)]'
          : 'bg-[var(--pg-warn-solid)]'
        : null;

    return (
      <button
        key={item.id}
        type="button"
        aria-label={item.label}
        onClick={(e) => {
          e.currentTarget.blur();
          onSelectTab(item.id);
        }}
        className={`group relative flex items-center px-[11px] py-2 rounded-[10px] border text-[13px] whitespace-nowrap transition-colors duration-150 outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-accent)] ${
          active
            ? 'border-[var(--pg-border)] bg-[var(--pg-surface)] text-[var(--pg-text)] font-medium shadow-xs'
            : 'border-transparent text-[var(--pg-text-secondary)] font-normal hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)]'
        }`}
      >
        {/* Fixed-rail icon (stays at exact same X offset during collapse/expand) */}
        <Icon
          className={`w-4 h-4 shrink-0 transition-colors duration-150 ${
            active ? 'text-[var(--pg-accent)]' : 'text-[var(--pg-text-muted)] group-hover:text-[var(--pg-text-secondary)]'
          }`}
        />

        {/* Label + right count smoothly collapse without shifting icon */}
        <span
          className={`flex items-center justify-between gap-2 overflow-hidden transition-all duration-200 ease-out motion-reduce:transition-none ${
            collapsed
              ? 'ml-2.5 lg:ml-0 lg:w-0 lg:flex-none lg:opacity-0 lg:pointer-events-none'
              : 'ml-2.5 flex-1 min-w-0 opacity-100'
          }`}
        >
          <span className="truncate">{item.label}</span>
          {count && count.total > 0 && (
            <span
              className={`text-[11px] font-mono tabular-nums px-1.5 py-0.5 rounded-md leading-none shrink-0 ${
                hasProblem
                  ? count.critical
                    ? 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)] font-semibold'
                    : 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)] font-semibold'
                  : 'text-[var(--pg-text-muted)]'
              }`}
            >
              {count.total}
            </span>
          )}
          {hasAlerts && (
            <span
              className={`text-[10.5px] font-mono font-semibold px-1.5 py-0.5 rounded-full tabular-nums leading-none shrink-0 ${
                criticalIncidentsCount > 0
                  ? 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)]'
                  : 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)]'
              }`}
            >
              {item.alertCount! > 99 ? '99+' : item.alertCount}
            </span>
          )}
        </span>

        {/* Collapsed status dot when alerts/problems exist */}
        {collapsed && dotTone && (
          <span
            aria-hidden="true"
            className={`hidden lg:block absolute top-1.5 right-1.5 w-2 h-2 rounded-full ring-2 ring-[var(--pg-sidebar)] ${dotTone}`}
          />
        )}

        {/* Cloudflare-style floating right tooltip when collapsed */}
        {collapsed && (
          <span
            role="tooltip"
            className="hidden lg:inline-flex pointer-events-none absolute left-full top-1/2 -translate-y-1/2 ml-2.5 z-50 px-2.5 py-1.5 rounded-lg border border-[var(--pg-border)] bg-[var(--pg-surface)] text-xs font-medium text-[var(--pg-text)] shadow-lg whitespace-nowrap items-center gap-2 opacity-0 -translate-x-1 group-hover:opacity-100 group-hover:translate-x-0 group-focus-visible:opacity-100 group-focus-visible:translate-x-0 transition-all duration-150 motion-reduce:transition-none"
          >
            <span>{item.label}</span>
            {count && count.total > 0 && (
              <span
                className={`text-[10.5px] font-mono tabular-nums px-1.5 py-0.5 rounded leading-none ${
                  hasProblem
                    ? count.critical
                      ? 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)]'
                      : 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)]'
                    : 'bg-[var(--pg-surface-elevated)] text-[var(--pg-text-muted)]'
                }`}
              >
                {count.total}
              </span>
            )}
            {hasAlerts && (
              <span
                className={`text-[10.5px] font-mono font-semibold px-1.5 py-0.5 rounded-full tabular-nums leading-none ${
                  criticalIncidentsCount > 0
                    ? 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)]'
                    : 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)]'
                }`}
              >
                {item.alertCount! > 99 ? '99+' : item.alertCount}
              </span>
            )}
          </span>
        )}
      </button>
    );
  };

  const renderUserMenuPanel = (closeMenu: () => void, align: 'up' | 'down' | 'right') => (
    <div
      role="menu"
      className={`absolute z-50 rounded-xl border border-[var(--pg-border)] bg-[var(--pg-surface)] p-1.5 shadow-xl min-w-[216px] ${
        align === 'up'
          ? 'bottom-full left-0 right-0 mb-2'
          : align === 'right'
            ? 'bottom-0 left-full ml-2.5'
            : 'top-full right-0 mt-2'
      }`}
    >
      <div className="px-2.5 py-1.5 mb-1 border-b border-[var(--pg-border-subtle)] flex items-center justify-between gap-2">
        <span className="text-xs font-medium text-[var(--pg-text)] truncate">{user.username}</span>
        <span className="text-[10.5px] font-mono text-[var(--pg-text-muted)] uppercase">{user.role}</span>
      </div>

      <button
        type="button"
        role="menuitem"
        onClick={() => {
          closeMenu();
          setShowSettings(true);
        }}
        className="w-full px-2.5 py-2 rounded-lg text-xs text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)] flex items-center gap-2.5 transition-colors duration-150"
      >
        <Settings className="w-3.5 h-3.5 text-[var(--pg-text-muted)]" />
        <span>{t('layout.settings')}</span>
      </button>

      <div className="my-1 border-t border-[var(--pg-border-subtle)]" />

      <button
        type="button"
        role="menuitem"
        onClick={() => {
          onToggleTheme();
        }}
        className="w-full px-2.5 py-2 rounded-lg text-xs text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)] flex items-center justify-between gap-2 transition-colors duration-150"
      >
        <span className="flex items-center gap-2.5">
          {theme === 'dark' ? (
            <Moon className="w-3.5 h-3.5 text-[var(--pg-text-muted)]" />
          ) : (
            <Sun className="w-3.5 h-3.5 text-[var(--pg-text-muted)]" />
          )}
          <span>{t('layout.theme')}</span>
        </span>
        <span className="text-[11px] font-medium px-1.5 py-0.5 rounded bg-[var(--pg-surface-elevated)] text-[var(--pg-text-secondary)]">
          {theme === 'dark' ? t('layout.dark') : t('layout.light')}
        </span>
      </button>

      <button
        type="button"
        role="menuitem"
        onClick={() => {
          setLocale(locale === 'zh-CN' ? 'en-US' : 'zh-CN');
        }}
        className="w-full px-2.5 py-2 rounded-lg text-xs text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)] flex items-center justify-between gap-2 transition-colors duration-150"
      >
        <span className="flex items-center gap-2.5">
          <Languages className="w-3.5 h-3.5 text-[var(--pg-text-muted)]" />
          <span>{t('layout.language')}</span>
        </span>
        <span className="text-[11px] font-mono px-1.5 py-0.5 rounded bg-[var(--pg-surface-elevated)] text-[var(--pg-text-secondary)]">
          {locale === 'zh-CN' ? '中文' : 'EN'}
        </span>
      </button>

      <div className="my-1 border-t border-[var(--pg-border-subtle)]" />

      <button
        type="button"
        role="menuitem"
        onClick={() => {
          closeMenu();
          onLogout();
        }}
        className="w-full px-2.5 py-2 rounded-lg text-xs text-[var(--pg-text-secondary)] hover:text-[var(--pg-danger)] hover:bg-[var(--pg-danger-soft)] flex items-center gap-2.5 transition-colors duration-150"
      >
        <LogOut className="w-3.5 h-3.5" />
        <span>{t('layout.signOut')}</span>
      </button>
    </div>
  );

  const userInitial = (user.username || 'A').slice(0, 1).toUpperCase();
  const collapseLabel = collapsed ? t('layout.expandSidebar') : t('layout.collapseSidebar');
  const shortcutKey = isMac ? '⌘ B' : 'Ctrl B';

  return (
    <div className="min-h-screen flex flex-col lg:flex-row bg-[var(--pg-canvas)] text-[var(--pg-text)]">
      {/* Collapsible Sidebar (Cloudflare-style smooth icon rail on desktop) */}
      <aside
        className={`w-full shrink-0 lg:sticky lg:top-0 lg:h-screen z-30 border-b lg:border-b-0 lg:border-r border-[var(--pg-border)] bg-[var(--pg-sidebar)] flex flex-col lg:transition-[width] lg:duration-200 lg:ease-out motion-reduce:transition-none ${
          collapsed ? 'lg:w-[60px]' : 'lg:w-56'
        }`}
      >
        {/* Brand Header (logo tile fixed at 16px X-offset in both expanded & collapsed states) */}
        <div className="h-14 shrink-0 px-2.5 flex items-center justify-between border-b border-[var(--pg-border-subtle)]">
          <button
            type="button"
            aria-label="PulseGrid"
            onClick={(e) => {
              e.currentTarget.blur();
              onSelectTab('overview');
            }}
            className="group relative flex items-center px-1.5 py-1 text-left outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-accent)] rounded-lg min-w-0"
          >
            <div className="w-7 h-7 rounded-lg bg-[var(--pg-accent-soft)] border border-[var(--pg-accent-border)] flex items-center justify-center text-[var(--pg-accent)] shrink-0 transition-colors duration-150">
              <Activity className="w-4 h-4" />
            </div>
            <div
              className={`overflow-hidden whitespace-nowrap transition-all duration-200 ease-out motion-reduce:transition-none ${
                collapsed ? 'ml-2.5 lg:ml-0 lg:w-0 lg:opacity-0' : 'ml-2.5 opacity-100'
              }`}
            >
              <div className="text-[13.5px] font-semibold tracking-tight leading-none text-[var(--pg-text)]">
                PulseGrid
              </div>
              <div className="text-[10px] text-[var(--pg-text-muted)] font-mono mt-1 tabular-nums">
                {version}
              </div>
            </div>
            {collapsed && (
              <span
                role="tooltip"
                className="hidden lg:inline-flex pointer-events-none absolute left-full top-1/2 -translate-y-1/2 ml-2.5 z-50 px-2.5 py-1.5 rounded-lg border border-[var(--pg-border)] bg-[var(--pg-surface)] text-xs font-medium text-[var(--pg-text)] shadow-lg whitespace-nowrap items-center gap-2 opacity-0 -translate-x-1 group-hover:opacity-100 group-hover:translate-x-0 transition-all duration-150 motion-reduce:transition-none"
              >
                <span>PulseGrid</span>
                <span className="text-[10px] font-mono text-[var(--pg-text-muted)]">{version}</span>
              </span>
            )}
          </button>

          {/* Mobile compact header controls */}
          <div className="flex items-center gap-1 lg:hidden">
            <button
              type="button"
              onClick={() => onSelectTab('incidents')}
              title={t('layout.openIncidents')}
              className="relative p-2 rounded-lg text-[var(--pg-text-secondary)] hover:bg-[var(--pg-surface-hover)] transition-colors duration-150"
            >
              <Bell className="w-4 h-4" />
              {activeIncidentsCount > 0 && (
                <span className="absolute top-1.5 right-1.5 w-2 h-2 rounded-full bg-[var(--pg-danger-solid)]" />
              )}
            </button>
            <button
              type="button"
              onClick={onExportReport}
              title={t('layout.exportReport')}
              className="p-2 rounded-lg text-[var(--pg-text-secondary)] hover:bg-[var(--pg-surface-hover)] transition-colors duration-150"
            >
              <FileBarChart2 className="w-4 h-4" />
            </button>
            <div className="relative" ref={mobileMenuRef}>
              <button
                type="button"
                onClick={() => setMobileMenuOpen((v) => !v)}
                title={t('layout.accountMenu')}
                className="w-8 h-8 rounded-lg bg-[var(--pg-surface-elevated)] border border-[var(--pg-border)] text-xs font-semibold text-[var(--pg-text)] flex items-center justify-center"
              >
                {userInitial}
              </button>
              {mobileMenuOpen && renderUserMenuPanel(() => setMobileMenuOpen(false), 'down')}
            </div>
            {primaryAction && primaryAction.type === 'single' && (
              <button
                type="button"
                onClick={primaryAction.onClick}
                className="pg-btn-primary px-2.5 py-1.5 rounded-lg text-xs font-semibold flex items-center gap-1 whitespace-nowrap"
              >
                <Plus className="w-3.5 h-3.5" /> {t('layout.add')}
              </button>
            )}
          </div>
        </div>

        {/* Grouped Navigation (overflow-visible on desktop so collapsed tooltips never clip) */}
        <nav className="px-2.5 py-3 flex lg:flex-col gap-1 overflow-x-auto lg:overflow-visible lg:flex-1">
          {renderNavButton({ id: 'overview', label: t('nav.overview'), icon: LayoutDashboard })}

          {collapsed ? (
            <div className="hidden lg:block mx-2 my-2 h-px bg-[var(--pg-border-subtle)]" aria-hidden="true" />
          ) : (
            <div className="hidden lg:block px-3 pt-4 pb-1 text-[10.5px] font-medium uppercase tracking-wider text-[var(--pg-text-muted)] whitespace-nowrap overflow-hidden">
              {t('nav.group.monitoring')}
            </div>
          )}
          {monitoringItems.map(renderNavButton)}

          {collapsed ? (
            <div className="hidden lg:block mx-2 my-2 h-px bg-[var(--pg-border-subtle)]" aria-hidden="true" />
          ) : (
            <div className="hidden lg:block px-3 pt-4 pb-1 text-[10.5px] font-medium uppercase tracking-wider text-[var(--pg-text-muted)] whitespace-nowrap overflow-hidden">
              {t('nav.group.alerting')}
            </div>
          )}
          {alertingItems.map(renderNavButton)}
        </nav>

        {/* Bottom Area: User Menu + Cloudflare-style Collapse/Expand Toggle (Desktop) */}
        <div className="hidden lg:flex lg:flex-col shrink-0 p-2.5 gap-1 border-t border-[var(--pg-border-subtle)]">
          {/* User & Preferences Menu */}
          <div className="relative" ref={userMenuRef}>
            {userMenuOpen && renderUserMenuPanel(() => setUserMenuOpen(false), collapsed ? 'right' : 'up')}
            <button
              type="button"
              onClick={() => setUserMenuOpen((v) => !v)}
              aria-expanded={userMenuOpen}
              aria-haspopup="menu"
              aria-label={t('layout.accountMenu')}
              className={`group relative w-full px-[5px] py-1.5 rounded-[10px] border flex items-center text-left transition-colors duration-150 outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-accent)] ${
                userMenuOpen
                  ? 'border-[var(--pg-border)] bg-[var(--pg-surface)]'
                  : 'border-transparent hover:bg-[var(--pg-surface-hover)]'
              }`}
            >
              <span className="w-7 h-7 rounded-lg bg-[var(--pg-accent-soft)] border border-[var(--pg-accent-border)] text-[var(--pg-accent)] text-xs font-semibold flex items-center justify-center shrink-0">
                {userInitial}
              </span>
              <span
                className={`flex items-center justify-between gap-2 overflow-hidden whitespace-nowrap transition-all duration-200 ease-out motion-reduce:transition-none ${
                  collapsed ? 'w-0 opacity-0 pointer-events-none' : 'ml-2.5 flex-1 min-w-0 opacity-100'
                }`}
              >
                <span className="min-w-0">
                  <span className="block text-xs font-medium text-[var(--pg-text)] truncate leading-tight">
                    {user.username}
                  </span>
                  <span className="block text-[10.5px] text-[var(--pg-text-muted)] truncate leading-tight mt-0.5">
                    {t('layout.settings')} · {theme === 'dark' ? t('layout.dark') : t('layout.light')}
                  </span>
                </span>
                <ChevronsUpDown className="w-3.5 h-3.5 text-[var(--pg-text-muted)] shrink-0" />
              </span>

              {collapsed && !userMenuOpen && (
                <span
                  role="tooltip"
                  className="pointer-events-none absolute left-full top-1/2 -translate-y-1/2 ml-2.5 z-50 px-2.5 py-1.5 rounded-lg border border-[var(--pg-border)] bg-[var(--pg-surface)] text-xs font-medium text-[var(--pg-text)] shadow-lg whitespace-nowrap opacity-0 -translate-x-1 group-hover:opacity-100 group-hover:translate-x-0 group-focus-visible:opacity-100 group-focus-visible:translate-x-0 transition-all duration-150 motion-reduce:transition-none"
                >
                  {user.username} · {t('layout.settings')}
                </span>
              )}
            </button>
          </div>

          {/* Cloudflare-style Sidebar Collapse / Expand Toggle with Ctrl+B Shortcut */}
          <button
            type="button"
            onClick={(e) => {
              e.currentTarget.blur();
              toggleCollapsed();
            }}
            aria-label={collapseLabel}
            aria-expanded={!collapsed}
            className="group relative w-full px-[11px] py-2 rounded-[10px] border border-transparent text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)] flex items-center text-xs transition-colors duration-150 outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-accent)]"
          >
            {collapsed ? (
              <PanelLeftOpen className="w-4 h-4 shrink-0" />
            ) : (
              <PanelLeftClose className="w-4 h-4 shrink-0" />
            )}

            <span
              className={`flex items-center justify-between gap-2 overflow-hidden whitespace-nowrap transition-all duration-200 ease-out motion-reduce:transition-none ${
                collapsed ? 'w-0 opacity-0 pointer-events-none' : 'ml-2.5 flex-1 min-w-0 opacity-100'
              }`}
            >
              <span className="truncate">{t('layout.collapseSidebar')}</span>
              <kbd className="text-[10px] font-mono px-1.5 py-0.5 rounded border border-[var(--pg-border-subtle)] bg-[var(--pg-surface)] text-[var(--pg-text-muted)] leading-none shrink-0">
                {shortcutKey}
              </kbd>
            </span>

            {/* Floating tooltip with Ctrl B shortcut (shown on hover when collapsed) */}
            {collapsed && (
              <span
                role="tooltip"
                className="pointer-events-none absolute left-full top-1/2 -translate-y-1/2 ml-2.5 z-50 px-2.5 py-1.5 rounded-lg border border-[var(--pg-border)] bg-[var(--pg-surface)] text-xs font-medium text-[var(--pg-text)] shadow-lg whitespace-nowrap inline-flex items-center gap-2 opacity-0 -translate-x-1 group-hover:opacity-100 group-hover:translate-x-0 group-focus-visible:opacity-100 group-focus-visible:translate-x-0 transition-all duration-150 motion-reduce:transition-none"
              >
                <span>{t('layout.expandSidebar')}</span>
                <kbd className="text-[10px] font-mono px-1.5 py-0.5 rounded border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)] text-[var(--pg-text-muted)] leading-none">
                  {shortcutKey}
                </kbd>
              </span>
            )}
          </button>
        </div>
      </aside>

      {/* Main Content */}
      <div className="flex-1 min-w-0 flex flex-col">
        {/* Desktop Top Header: Breadcrumb on left, Status + Global Actions on right */}
        <header className="hidden lg:flex h-14 px-7 items-center justify-between gap-4 border-b border-[var(--pg-border)] bg-[var(--pg-sidebar)]/85 backdrop-blur-md sticky top-0 z-20">
          {/* Breadcrumbs */}
          <nav aria-label="Breadcrumb" className="flex items-center gap-1.5 text-xs min-w-0">
            {breadcrumbs.map((crumb, idx) => {
              const isLast = idx === breadcrumbs.length - 1;
              return (
                <React.Fragment key={`${crumb.label}-${idx}`}>
                  {idx > 0 && <ChevronRight className="w-3.5 h-3.5 text-[var(--pg-text-muted)] shrink-0 opacity-65" />}
                  {crumb.onClick && !isLast ? (
                    <button
                      type="button"
                      onClick={crumb.onClick}
                      className="text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] transition-colors duration-150 whitespace-nowrap"
                    >
                      {crumb.label}
                    </button>
                  ) : (
                    <span
                      className={`truncate ${
                        isLast ? 'font-medium text-[var(--pg-text)]' : 'text-[var(--pg-text-muted)]'
                      }`}
                    >
                      {crumb.label}
                    </span>
                  )}
                </React.Fragment>
              );
            })}
          </nav>

          {/* Right Action Cluster */}
          <div className="flex items-center gap-1.5 shrink-0">
            {/* Live Stream Indicator */}
            <div
              title={t('layout.stream')}
              className="px-2.5 py-1 rounded-lg bg-[var(--pg-surface)] border border-[var(--pg-border-subtle)] flex items-center gap-1.5 text-[11.5px] font-medium whitespace-nowrap"
            >
              <span
                className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                  sseConnected ? 'bg-[var(--pg-ok-solid)] pg-breathe' : 'bg-[var(--pg-warn-solid)]'
                }`}
              />
              <span className={sseConnected ? 'text-[var(--pg-ok)]' : 'text-[var(--pg-warn)]'}>
                {sseConnected ? t('layout.live') : t('layout.polling')}
              </span>
            </div>

            {/* Alert Bell */}
            <button
              type="button"
              onClick={() => onSelectTab('incidents')}
              title={t('layout.openIncidents')}
              className={`px-2.5 py-1.5 rounded-lg text-xs font-medium flex items-center gap-1.5 transition-colors duration-150 whitespace-nowrap tabular-nums ${
                activeIncidentsCount > 0
                  ? criticalIncidentsCount > 0
                    ? 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)] border border-[var(--pg-danger-border)]'
                    : 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)] border border-[var(--pg-warn-border)]'
                  : 'text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface)]'
              }`}
            >
              <Bell className="w-3.5 h-3.5" />
              <span>{activeIncidentsCount > 99 ? '99+' : activeIncidentsCount}</span>
            </button>

            {/* Export Report */}
            <button
              type="button"
              onClick={onExportReport}
              title={t('layout.exportReport')}
              className="px-2.5 py-1.5 rounded-lg text-xs font-medium text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface)] flex items-center gap-1.5 transition-colors duration-150 whitespace-nowrap"
            >
              <FileBarChart2 className="w-3.5 h-3.5" /> {t('layout.exportReport')}
            </button>

            {/* Contextual Primary Add Action */}
            {primaryAction && (
              <>
                <div className="w-px h-4 bg-[var(--pg-border)] mx-1" />
                {primaryAction.type === 'single' ? (
                  <button
                    type="button"
                    onClick={primaryAction.onClick}
                    className="pg-btn-primary px-3.5 py-1.5 rounded-[10px] text-xs font-semibold flex items-center gap-1.5 whitespace-nowrap"
                  >
                    <Plus className="w-3.5 h-3.5" /> {primaryAction.label}
                  </button>
                ) : (
                  <div className="relative" ref={addMenuRef}>
                    <button
                      type="button"
                      onClick={() => setAddMenuOpen((v) => !v)}
                      aria-expanded={addMenuOpen}
                      aria-haspopup="menu"
                      className="pg-btn-primary px-3.5 py-1.5 rounded-[10px] text-xs font-semibold flex items-center gap-1.5 whitespace-nowrap"
                    >
                      <Plus className="w-3.5 h-3.5" />
                      {primaryAction.label}
                      <ChevronDown className="w-3.5 h-3.5 opacity-80" />
                    </button>
                    {addMenuOpen && (
                      <div
                        role="menu"
                        className="absolute right-0 top-full mt-2 z-40 w-64 rounded-xl border border-[var(--pg-border)] bg-[var(--pg-surface)] p-1.5 shadow-xl"
                      >
                        {primaryAction.items.map((item) => (
                          <button
                            key={item.id}
                            type="button"
                            role="menuitem"
                            onClick={() => {
                              setAddMenuOpen(false);
                              item.onClick();
                            }}
                            className="w-full px-2.5 py-2 rounded-lg text-left hover:bg-[var(--pg-surface-hover)] flex items-start gap-2.5 transition-colors duration-150"
                          >
                            <div className="mt-0.5 w-7 h-7 rounded-lg bg-[var(--pg-accent-soft)] flex items-center justify-center shrink-0">
                              <AddItemIcon kind={item.icon} />
                            </div>
                            <div className="min-w-0">
                              <div className="text-xs font-medium text-[var(--pg-text)] leading-snug">
                                {item.label}
                              </div>
                              <div className="text-[11px] text-[var(--pg-text-muted)] leading-snug mt-0.5">
                                {item.desc}
                              </div>
                            </div>
                          </button>
                        ))}
                      </div>
                    )}
                  </div>
                )}
              </>
            )}
          </div>
        </header>

        <main className="flex-1 px-4 sm:px-6 lg:px-7 py-5 max-w-[1440px] w-full mx-auto">
          {hero && (
            <header className="mb-4 flex items-end justify-between gap-4">
              <div className="min-w-0">
                <h1 className="text-[22px] leading-snug font-semibold tracking-tight text-[var(--pg-text)]">
                  {hero.title}
                </h1>
                <p className="mt-0.5 text-[13px] text-[var(--pg-text-secondary)]">{hero.subtitle}</p>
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
