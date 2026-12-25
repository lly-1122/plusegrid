import React, { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import {
  Activity,
  Bell,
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
  RefreshCw,
  Router,
  Search,
  Server,
  Settings,
  Sun,
} from 'lucide-react';
import { formatDurationSec } from '../api/client';
import { useI18n } from '../i18n';
import type { MotionMode } from '../pages/LoginPage';
import type { User } from '../types/monitor';
import { SettingsModal } from './SettingsModal';
import { TelemetryFieldCanvas } from './TelemetryFieldCanvas';
import { Button, IconButton, useViewportTier } from './ui';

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
  motionMode: MotionMode;
  onChangeMotionMode: (next: MotionMode) => void;
  routeTransitionKey: string;
  sseConnected: boolean;
  lastSyncedAt: number | null;
  syncing?: boolean;
  onForceSync: () => void;
  breadcrumbs: BreadcrumbItem[];
  onExportReport: () => void;
  onOpenCommandPalette: () => void;
  onLogout: () => void;
  children: React.ReactNode;
}

const SIDEBAR_COLLAPSED_KEY = 'pg_sidebar_collapsed';

function isEditableTarget(el: EventTarget | null): boolean {
  if (!(el instanceof HTMLElement)) return false;
  const tag = el.tagName;
  return tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT' || el.isContentEditable;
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
  motionMode,
  onChangeMotionMode,
  routeTransitionKey,
  sseConnected,
  lastSyncedAt,
  syncing = false,
  onForceSync,
  breadcrumbs,
  onExportReport,
  onOpenCommandPalette,
  onLogout,
  children,
}: LayoutProps) {
  const { t, locale, setLocale } = useI18n();
  const { isMobile, isCompact } = useViewportTier();
  const [showSettings, setShowSettings] = useState(false);
  const [userMenuOpen, setUserMenuOpen] = useState(false);
  const [mobileMenuOpen, setMobileMenuOpen] = useState(false);
  const [compactDrawerOpen, setCompactDrawerOpen] = useState(false);
  const [reducedMotion, setReducedMotion] = useState(false);
  const [nowSec, setNowSec] = useState(() => Math.floor(Date.now() / 1000));
  const [desktopCollapsed, setDesktopCollapsed] = useState<boolean>(() => {
    try {
      return localStorage.getItem(SIDEBAR_COLLAPSED_KEY) === '1';
    } catch {
      return false;
    }
  });

  // Effective sidebar collapsed state:
  // - desktop (>=1180px): respects user's saved collapsed toggle
  // - compact (768..1179px): auto-collapses to 60px rail unless overlay drawer is opened
  const collapsed = isCompact ? !compactDrawerOpen : desktopCollapsed;

  useEffect(() => {
    if (!isCompact) {
      setCompactDrawerOpen(false);
    }
  }, [isCompact]);

  useEffect(() => {
    const mq = window.matchMedia('(prefers-reduced-motion: reduce)');
    setReducedMotion(mq.matches);
    const handler = (e: MediaQueryListEvent) => setReducedMotion(e.matches);
    mq.addEventListener('change', handler);
    return () => mq.removeEventListener('change', handler);
  }, []);

  useEffect(() => {
    const timer = window.setInterval(() => {
      setNowSec(Math.floor(Date.now() / 1000));
    }, 5000);
    return () => window.clearInterval(timer);
  }, []);

  const isMac =
    typeof navigator !== 'undefined' && /Mac|iPhone|iPad|iPod/i.test(navigator.platform || navigator.userAgent);

  const toggleCollapsed = useCallback(() => {
    if (isCompact) {
      setCompactDrawerOpen((v) => !v);
      return;
    }
    setDesktopCollapsed((prev) => {
      const next = !prev;
      try {
        localStorage.setItem(SIDEBAR_COLLAPSED_KEY, next ? '1' : '0');
      } catch {
        // ignore storage errors
      }
      return next;
    });
  }, [isCompact]);

  const userMenuRef = useRef<HTMLDivElement>(null);
  const mobileMenuRef = useRef<HTMLDivElement>(null);
  const navRef = useRef<HTMLElement>(null);
  const navBtnRefs = useRef<Map<NavTab, HTMLButtonElement>>(new Map());
  const [navPill, setNavPill] = useState<{
    top: number;
    left: number;
    width: number;
    height: number;
    ready: boolean;
    animate: boolean;
  }>({ top: 0, left: 0, width: 0, height: 0, ready: false, animate: false });

  const measureNavPill = useCallback(
    (allowAnimate: boolean) => {
      const btn = navBtnRefs.current.get(activeTab);
      if (!btn) return;
      const top = btn.offsetTop;
      const left = btn.offsetLeft;
      const width = btn.offsetWidth;
      const height = btn.offsetHeight;
      setNavPill((prev) => {
        if (
          prev.ready &&
          prev.top === top &&
          prev.left === left &&
          prev.width === width &&
          prev.height === height
        ) {
          return allowAnimate && !prev.animate ? { ...prev, animate: true } : prev;
        }
        return {
          top,
          left,
          width,
          height,
          ready: width > 0 && height > 0,
          animate: prev.ready && allowAnimate,
        };
      });
    },
    [activeTab],
  );

  useLayoutEffect(() => {
    if (!isMobile) {
      measureNavPill(true);
    }
  }, [measureNavPill, showLogsTab, isMobile]);

  useLayoutEffect(() => {
    const el = navRef.current;
    if (!el || isMobile || typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(() => measureNavPill(false));
    ro.observe(el);
    return () => ro.disconnect();
  }, [measureNavPill, collapsed, isMobile]);

  useEffect(() => {
    const onPointerDown = (e: MouseEvent) => {
      const target = e.target as Node;
      if (userMenuOpen && userMenuRef.current && !userMenuRef.current.contains(target)) {
        setUserMenuOpen(false);
      }
      if (mobileMenuOpen && mobileMenuRef.current && !mobileMenuRef.current.contains(target)) {
        setMobileMenuOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        setUserMenuOpen(false);
        setMobileMenuOpen(false);
        setCompactDrawerOpen(false);
        return;
      }
      if ((e.ctrlKey || e.metaKey) && !e.shiftKey && !e.altKey) {
        const key = e.key.toLowerCase();
        if (key === 'k') {
          e.preventDefault();
          onOpenCommandPalette();
          return;
        }
        if (key === 'b' && !isEditableTarget(e.target)) {
          e.preventDefault();
          toggleCollapsed();
        }
      }
    };
    document.addEventListener('mousedown', onPointerDown);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onPointerDown);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [userMenuOpen, mobileMenuOpen, toggleCollapsed, onOpenCommandPalette]);

  type NavItemDef = {
    id: NavTab;
    label: string;
    shortLabel: string;
    icon: React.ComponentType<{ className?: string }>;
    count?: NavCategoryCount;
    alertCount?: number;
  };

  const overviewItem: NavItemDef = {
    id: 'overview',
    label: t('nav.overview'),
    shortLabel: t('nav.short.overview'),
    icon: LayoutDashboard,
  };

  const monitoringItems: NavItemDef[] = [
    { id: 'hosts', label: t('nav.hosts'), shortLabel: t('nav.short.hosts'), icon: Server, count: navCounts.hosts },
    { id: 'network', label: t('nav.network'), shortLabel: t('nav.short.network'), icon: Router, count: navCounts.network },
    { id: 'monitors', label: t('nav.monitors'), shortLabel: t('nav.short.monitors'), icon: Globe, count: navCounts.monitors },
    ...(showLogsTab
      ? [{ id: 'logs' as NavTab, label: t('nav.logs'), shortLabel: t('nav.short.logs'), icon: FileText }]
      : []),
  ];

  const alertingItems: NavItemDef[] = [
    {
      id: 'incidents',
      label: t('nav.incidents'),
      shortLabel: t('nav.short.incidents'),
      icon: Bell,
      alertCount: activeIncidentsCount,
    },
  ];

  const mobileDockItems: NavItemDef[] = [overviewItem, ...monitoringItems, ...alertingItems];

  const handleNavClick = (id: NavTab) => {
    onSelectTab(id);
    if (isCompact) {
      setCompactDrawerOpen(false);
    }
  };

  const getItemDotTone = (item: NavItemDef): string | null => {
    const count = item.count;
    const hasProblem = Boolean(count && count.problem > 0);
    const hasAlerts = item.alertCount !== undefined && item.alertCount > 0;
    if (hasAlerts) {
      return criticalIncidentsCount > 0 ? 'bg-[var(--pg-danger-solid)]' : 'bg-[var(--pg-warn-solid)]';
    }
    if (hasProblem) {
      return count?.critical ? 'bg-[var(--pg-danger-solid)]' : 'bg-[var(--pg-warn-solid)]';
    }
    return null;
  };

  const renderNavButton = (item: NavItemDef) => {
    const Icon = item.icon;
    const active = activeTab === item.id;
    const count = item.count;
    const hasProblem = Boolean(count && count.problem > 0);
    const hasAlerts = item.alertCount !== undefined && item.alertCount > 0;
    const dotTone = getItemDotTone(item);

    return (
      <button
        key={item.id}
        ref={(node) => {
          if (node) navBtnRefs.current.set(item.id, node);
          else navBtnRefs.current.delete(item.id);
        }}
        type="button"
        aria-label={item.label}
        onClick={(e) => {
          e.currentTarget.blur();
          handleNavClick(item.id);
        }}
        className={`pg-tactile-subtle group relative z-10 flex items-center h-8 px-3 rounded-[6px] border text-sm whitespace-nowrap select-none outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)] ${
          active
            ? `${
                navPill.ready ? 'border-transparent bg-transparent' : 'border-transparent bg-[var(--pg-nav-active)]'
              } text-[var(--pg-text)] font-medium`
            : 'border-transparent text-[var(--pg-text-muted)] font-normal hover:text-[var(--pg-text)] hover:bg-[var(--pg-nav-hover)]'
        }`}
      >
        <Icon
          className={`w-4 h-4 shrink-0 ${
            active ? 'text-[var(--pg-text)]' : 'text-[var(--pg-text-muted)] group-hover:text-[var(--pg-text-secondary)]'
          }`}
        />

        <span
          className={`flex items-center justify-between gap-2 overflow-hidden transition-all duration-200 ease-out motion-reduce:transition-none ${
            collapsed
              ? 'ml-0 w-0 flex-none opacity-0 pointer-events-none'
              : 'ml-2.5 flex-1 min-w-0 opacity-100'
          }`}
        >
          <span className="truncate">{item.label}</span>
          {count && count.total > 0 && (
            <span
              className={`text-[11px] tabular-nums px-1.5 py-0.5 rounded leading-none shrink-0 ${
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

        {collapsed && dotTone && (
          <span
            aria-hidden="true"
            className={`absolute top-1.5 right-1.5 w-2 h-2 rounded-full ring-2 ring-[var(--pg-sidebar)] ${dotTone}`}
          />
        )}

        {collapsed && (
          <span
            role="tooltip"
            className="pointer-events-none absolute left-full top-1/2 -translate-y-1/2 ml-2.5 z-50 px-2.5 py-1.5 rounded-[6px] border border-[var(--pg-border)] bg-[var(--pg-surface)] text-xs font-medium text-[var(--pg-text)] shadow-lg whitespace-nowrap inline-flex items-center gap-2 opacity-0 -translate-x-1 group-hover:opacity-100 group-hover:translate-x-0 group-focus-visible:opacity-100 group-focus-visible:translate-x-0 transition-all duration-150 motion-reduce:transition-none"
          >
            <span>{item.label}</span>
            {count && count.total > 0 && (
              <span
                className={`text-[10.5px] font-mono tabular-nums px-1.5 py-0.5 rounded-full leading-none ${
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
      className={`pg-pop-enter absolute z-50 rounded-xl border border-[var(--pg-border)] bg-[var(--pg-surface)] p-1.5 shadow-xl min-w-[216px] ${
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
        className="pg-tactile-subtle w-full px-2.5 py-1.5 rounded-[6px] text-xs text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)] flex items-center gap-2.5"
      >
        <Settings className="w-3.5 h-3.5 text-[var(--pg-text-muted)]" />
        <span>{t('layout.settings')}</span>
      </button>

      <div className="my-1 border-t border-[var(--pg-border-subtle)]" />

      <button
        type="button"
        role="menuitem"
        onClick={() => onToggleTheme()}
        className="pg-tactile-subtle w-full px-2.5 py-1.5 rounded-[6px] text-xs text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)] flex items-center justify-between gap-2"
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
        onClick={() => setLocale(locale === 'zh-CN' ? 'en-US' : 'zh-CN')}
        className="pg-tactile-subtle w-full px-2.5 py-1.5 rounded-[6px] text-xs text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)] flex items-center justify-between gap-2"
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
        className="pg-tactile-subtle w-full px-2.5 py-1.5 rounded-[6px] text-xs text-[var(--pg-text-secondary)] hover:text-[var(--pg-danger)] hover:bg-[var(--pg-danger-soft)] flex items-center gap-2.5"
      >
        <LogOut className="w-3.5 h-3.5" />
        <span>{t('layout.signOut')}</span>
      </button>
    </div>
  );

  const userInitial = (user.username || 'A').slice(0, 1).toUpperCase();
  const collapseLabel = collapsed ? t('layout.expandSidebar') : t('layout.collapseSidebar');
  const shortcutB = isMac ? '⌘ B' : 'Ctrl B';
  const shortcutK = isMac ? '⌘ K' : 'Ctrl K';
  const showConsoleParticles = motionMode === 'full' && !reducedMotion && !showSettings;

  // Live freshness calculation
  const syncAgeSec = lastSyncedAt ? Math.max(0, nowSec - lastSyncedAt) : 0;
  const isStale = !sseConnected || (lastSyncedAt !== null && syncAgeSec >= 25);
  const syncAgeText =
    lastSyncedAt === null || syncAgeSec < 6
      ? t('layout.syncedJustNow')
      : t('layout.syncedAgo', { age: formatDurationSec(syncAgeSec) });
  const freshnessTooltip = `${sseConnected ? t('layout.stream') : t('layout.polling')} · ${syncAgeText} (${t('layout.syncNow')})`;

  const lastCrumb = breadcrumbs[breadcrumbs.length - 1];
  const parentCrumb = breadcrumbs.length > 1 ? breadcrumbs[breadcrumbs.length - 2] : undefined;

  return (
    <div className="min-h-screen flex flex-col md:flex-row bg-[var(--pg-canvas)] text-[var(--pg-text)]">
      {/* Compact-tier spacer so floating expanded drawer never squishes main charts/tables */}
      {isCompact && compactDrawerOpen && (
        <>
          <div className="hidden md:block w-[60px] shrink-0" aria-hidden="true" />
          <div
            aria-hidden="true"
            onClick={() => setCompactDrawerOpen(false)}
            className="hidden md:block fixed inset-0 z-30 bg-[var(--pg-scrim)]/60 backdrop-blur-[1px]"
          />
        </>
      )}

      {/* Tablet / Split-Screen (768..1179px) & Desktop (>=1180px) Left Sidebar */}
      <aside
        className={`hidden md:flex shrink-0 border-r border-[var(--pg-border)] bg-[var(--pg-sidebar)] flex-col transition-[width] duration-200 ease-out motion-reduce:transition-none ${
          isCompact && compactDrawerOpen
            ? 'fixed inset-y-0 left-0 z-40 w-[216px] shadow-2xl'
            : `sticky top-0 h-screen z-30 ${collapsed ? 'w-[60px]' : 'w-[216px]'}`
        }`}
      >
        {/* Brand Header */}
        <div className="h-14 shrink-0 px-3 flex items-center justify-between border-b border-[var(--pg-border-subtle)]">
          <button
            type="button"
            aria-label="PulseGrid"
            onClick={(e) => {
              e.currentTarget.blur();
              handleNavClick('overview');
            }}
            className="pg-tactile-subtle group relative flex items-center px-1.5 py-1 text-left outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)] rounded-[6px] min-w-0"
          >
            <div className="w-7 h-7 rounded-[6px] bg-[var(--pg-accent)] flex items-center justify-center text-[var(--pg-accent-fg)] shrink-0">
              <Activity className="w-4 h-4" />
            </div>
            <div
              className={`overflow-hidden whitespace-nowrap transition-all duration-200 ease-out motion-reduce:transition-none ${
                collapsed ? 'ml-0 w-0 opacity-0' : 'ml-2.5 opacity-100'
              }`}
            >
              <div className="text-[15px] font-semibold tracking-[-0.02em] leading-none text-[var(--pg-text)]">
                PulseGrid
              </div>
              <div className="text-[10px] text-[var(--pg-text-muted)] font-mono mt-1 tabular-nums">
                {version}
              </div>
            </div>
            {collapsed && (
              <span
                role="tooltip"
                className="pointer-events-none absolute left-full top-1/2 -translate-y-1/2 ml-2.5 z-50 px-2.5 py-1.5 rounded-[6px] border border-[var(--pg-border)] bg-[var(--pg-surface)] text-xs font-medium text-[var(--pg-text)] shadow-lg whitespace-nowrap inline-flex items-center gap-2 opacity-0 -translate-x-1 group-hover:opacity-100 group-hover:translate-x-0 transition-all duration-150 motion-reduce:transition-none"
              >
                <span>PulseGrid</span>
                <span className="text-[10px] font-mono text-[var(--pg-text-muted)]">{version}</span>
              </span>
            )}
          </button>
        </div>

        {/* Cloudflare-style Quick Search trigger (Ctrl+K) */}
        <div className="px-3 pt-3 pb-1">
          <button
            type="button"
            aria-label={t('cmd.quickSearch')}
            onClick={(e) => {
              e.currentTarget.blur();
              onOpenCommandPalette();
            }}
            className="pg-tactile-subtle group relative w-full h-8 px-2.5 rounded-[6px] border border-[var(--pg-border)] bg-transparent hover:bg-[var(--pg-nav-hover)] hover:border-[var(--pg-border-strong)] text-[13px] text-[var(--pg-text-muted)] hover:text-[var(--pg-text-secondary)] flex items-center outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)]"
          >
            <Search className="w-4 h-4 shrink-0" />
            <span
              className={`flex items-center justify-between gap-2 overflow-hidden whitespace-nowrap transition-all duration-200 ease-out motion-reduce:transition-none ${
                collapsed ? 'w-0 opacity-0 pointer-events-none' : 'ml-2.5 flex-1 min-w-0 opacity-100'
              }`}
            >
              <span className="truncate">{t('cmd.quickSearch')}</span>
              <kbd className="text-[10px] font-mono px-1.5 py-0.5 rounded border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)] text-[var(--pg-text-muted)] leading-none shrink-0">
                {shortcutK}
              </kbd>
            </span>
            {collapsed && (
              <span
                role="tooltip"
                className="pointer-events-none absolute left-full top-1/2 -translate-y-1/2 ml-2.5 z-50 px-2.5 py-1.5 rounded-[6px] border border-[var(--pg-border)] bg-[var(--pg-surface)] text-xs font-medium text-[var(--pg-text)] shadow-lg whitespace-nowrap inline-flex items-center gap-2 opacity-0 -translate-x-1 group-hover:opacity-100 group-hover:translate-x-0 group-focus-visible:opacity-100 group-focus-visible:translate-x-0 transition-all duration-150 motion-reduce:transition-none"
              >
                <span>{t('cmd.quickSearch')}</span>
                <kbd className="text-[10px] font-mono px-1.5 py-0.5 rounded border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)] text-[var(--pg-text-muted)] leading-none">
                  {shortcutK}
                </kbd>
              </span>
            )}
          </button>
        </div>

        {/* Grouped Navigation with Gliding Vertical Active Pill */}
        <nav
          ref={navRef}
          className="relative px-2 py-2 flex flex-col gap-0.5 flex-1 overflow-visible"
        >
          {navPill.ready && (
            <span
              aria-hidden="true"
              style={{
                left: `${navPill.left}px`,
                width: `${navPill.width}px`,
                height: `${navPill.height}px`,
                transform: `translate3d(0, ${navPill.top}px, 0)`,
              }}
              className={`pointer-events-none absolute top-0 z-0 rounded-[6px] bg-[var(--pg-nav-active)] ${
                navPill.animate
                  ? 'transition-[transform,height] duration-[240ms] ease-[cubic-bezier(0.22,1,0.36,1)] motion-reduce:transition-none'
                  : ''
              }`}
            />
          )}

          {renderNavButton(overviewItem)}

          {collapsed ? (
            <div className="mx-2 my-2 h-px bg-[var(--pg-border-subtle)]" aria-hidden="true" />
          ) : (
            <div className="px-3 pt-4 pb-1 text-xs font-medium text-[var(--pg-text-muted)] whitespace-nowrap overflow-hidden">
              {t('nav.group.monitoring')}
            </div>
          )}
          {monitoringItems.map(renderNavButton)}

          {collapsed ? (
            <div className="mx-2 my-2 h-px bg-[var(--pg-border-subtle)]" aria-hidden="true" />
          ) : (
            <div className="px-3 pt-4 pb-1 text-xs font-medium text-[var(--pg-text-muted)] whitespace-nowrap overflow-hidden">
              {t('nav.group.alerting')}
            </div>
          )}
          {alertingItems.map(renderNavButton)}
        </nav>

        {/* Bottom Area: User Menu + Collapse/Expand Toggle */}
        <div className="flex flex-col shrink-0 p-2 gap-0.5 border-t border-[var(--pg-border-subtle)]">
          <div className="relative" ref={userMenuRef}>
            {userMenuOpen && renderUserMenuPanel(() => setUserMenuOpen(false), collapsed ? 'right' : 'up')}
            <button
              type="button"
              onClick={() => setUserMenuOpen((v) => !v)}
              aria-expanded={userMenuOpen}
              aria-haspopup="menu"
              aria-label={t('layout.accountMenu')}
              className={`pg-tactile-subtle group relative w-full px-[5px] py-1.5 rounded-[6px] border flex items-center text-left select-none outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)] ${
                userMenuOpen
                  ? 'border-[var(--pg-border)] bg-[var(--pg-surface)]'
                  : 'border-transparent hover:bg-[var(--pg-surface-hover)]'
              }`}
            >
              <span className="w-7 h-7 rounded-[6px] bg-[var(--pg-accent)] text-[var(--pg-accent-fg)] text-xs font-semibold flex items-center justify-center shrink-0">
                {userInitial}
              </span>
              <span
                className={`flex items-center justify-between gap-2 overflow-hidden whitespace-nowrap transition-all duration-200 ease-out motion-reduce:transition-none ${
                  collapsed ? 'w-0 opacity-0 pointer-events-none' : 'ml-2.5 flex-1 min-w-0 opacity-100'
                }`}
              >
                <span className="min-w-0">
                  <span className="block text-[13px] font-medium text-[var(--pg-text)] truncate leading-tight">
                    {user.username}
                  </span>
                  <span className="block text-[11px] text-[var(--pg-text-muted)] truncate leading-tight mt-0.5">
                    {t('layout.settings')} · {theme === 'dark' ? t('layout.dark') : t('layout.light')}
                  </span>
                </span>
                <ChevronsUpDown className="w-3.5 h-3.5 text-[var(--pg-text-muted)] shrink-0" />
              </span>

              {collapsed && !userMenuOpen && (
                <span
                  role="tooltip"
                  className="pointer-events-none absolute left-full top-1/2 -translate-y-1/2 ml-2.5 z-50 px-2.5 py-1.5 rounded-[6px] border border-[var(--pg-border)] bg-[var(--pg-surface)] text-xs font-medium text-[var(--pg-text)] shadow-lg whitespace-nowrap opacity-0 -translate-x-1 group-hover:opacity-100 group-hover:translate-x-0 group-focus-visible:opacity-100 group-focus-visible:translate-x-0 transition-all duration-150 motion-reduce:transition-none"
                >
                  {user.username} · {t('layout.settings')}
                </span>
              )}
            </button>
          </div>

          <button
            type="button"
            onClick={(e) => {
              e.currentTarget.blur();
              toggleCollapsed();
            }}
            aria-label={collapseLabel}
            aria-expanded={!collapsed}
            className="pg-tactile-subtle group relative w-full h-8 px-3 rounded-[6px] border border-transparent text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-nav-hover)] flex items-center text-sm select-none outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)]"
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
                {shortcutB}
              </kbd>
            </span>

            {collapsed && (
              <span
                role="tooltip"
                className="pointer-events-none absolute left-full top-1/2 -translate-y-1/2 ml-2.5 z-50 px-2.5 py-1.5 rounded-[6px] border border-[var(--pg-border)] bg-[var(--pg-surface)] text-xs font-medium text-[var(--pg-text)] shadow-lg whitespace-nowrap inline-flex items-center gap-2 opacity-0 -translate-x-1 group-hover:opacity-100 group-hover:translate-x-0 group-focus-visible:opacity-100 group-focus-visible:translate-x-0 transition-all duration-150 motion-reduce:transition-none"
              >
                <span>{t('layout.expandSidebar')}</span>
                <kbd className="text-[10px] font-mono px-1.5 py-0.5 rounded border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)] text-[var(--pg-text-muted)] leading-none">
                  {shortcutB}
                </kbd>
              </span>
            )}
          </button>
        </div>
      </aside>

      {/* Mobile (<768px) Sticky Top Bar */}
      <header className="md:hidden sticky top-0 z-30 h-[52px] px-3.5 border-b border-[var(--pg-border)] bg-[var(--pg-sidebar)]/88 backdrop-blur-md flex items-center justify-between gap-2">
        <div className="flex items-center gap-2 min-w-0">
          <button
            type="button"
            aria-label="PulseGrid"
            onClick={() => onSelectTab('overview')}
            className="pg-tactile w-7 h-7 rounded-[6px] bg-[var(--pg-accent)] flex items-center justify-center text-[var(--pg-accent-fg)] shrink-0"
          >
            <Activity className="w-4 h-4" />
          </button>
          <div className="flex items-center gap-1 min-w-0 text-xs">
            {parentCrumb?.onClick ? (
              <>
                <button
                  type="button"
                  onClick={parentCrumb.onClick}
                  className="text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] truncate max-w-[84px]"
                >
                  {parentCrumb.label}
                </button>
                <ChevronRight className="w-3 h-3 text-[var(--pg-text-muted)] shrink-0 opacity-65" />
              </>
            ) : null}
            <span className="font-semibold text-[var(--pg-text)] truncate">
              {lastCrumb?.label || 'PulseGrid'}
            </span>
          </div>
        </div>

        <div className="flex items-center gap-1 shrink-0">
          <button
            type="button"
            onClick={onForceSync}
            title={freshnessTooltip}
            aria-label={freshnessTooltip}
            className="pg-tactile h-7 px-2 rounded-[6px] border border-[var(--pg-border-subtle)] bg-[var(--pg-surface)] inline-flex items-center gap-1.5 text-[11px] tabular-nums"
          >
            <span
              className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                sseConnected ? 'bg-[var(--pg-ok-solid)] pg-breathe' : 'bg-[var(--pg-warn-solid)]'
              }`}
            />
            <RefreshCw className={`w-3 h-3 text-[var(--pg-text-muted)] ${syncing ? 'animate-spin' : ''}`} />
          </button>
          <IconButton
            label={t('cmd.quickSearch')}
            variant="ghost"
            size="sm"
            icon={<Search className="w-4 h-4" />}
            onClick={onOpenCommandPalette}
          />
          <IconButton
            label={t('layout.exportReport')}
            variant="ghost"
            size="sm"
            icon={<FileBarChart2 className="w-4 h-4" />}
            onClick={onExportReport}
          />
          <div className="relative" ref={mobileMenuRef}>
            <button
              type="button"
              onClick={() => setMobileMenuOpen((v) => !v)}
              aria-label={t('layout.accountMenu')}
              title={t('layout.accountMenu')}
              className="pg-tactile w-7 h-7 rounded-[6px] bg-[var(--pg-surface-elevated)] border border-[var(--pg-border)] text-xs font-semibold text-[var(--pg-text)] flex items-center justify-center"
            >
              {userInitial}
            </button>
            {mobileMenuOpen && renderUserMenuPanel(() => setMobileMenuOpen(false), 'down')}
          </div>
        </div>
      </header>

      {/* Main Content with Top-Horizon Ambient Telemetry Field */}
      <div className="relative flex-1 min-w-0 flex flex-col overflow-x-clip">
        {/* Console Horizon Ambient Layer */}
        <div
          aria-hidden="true"
          className="pg-console-horizon pointer-events-none absolute inset-x-0 top-0 h-[280px] z-0"
          style={{
            maskImage: 'linear-gradient(to bottom, rgba(0,0,0,0.95) 0%, rgba(0,0,0,0.45) 48%, transparent 100%)',
            WebkitMaskImage: 'linear-gradient(to bottom, rgba(0,0,0,0.95) 0%, rgba(0,0,0,0.45) 48%, transparent 100%)',
          }}
        >
          {showConsoleParticles && (
            <TelemetryFieldCanvas
              variant="console"
              theme={theme}
              paused={!showConsoleParticles}
              className="w-full h-full"
            />
          )}
        </div>

        {/* Tablet & Desktop (>=768px) Global Header */}
        <header className="hidden md:flex h-14 px-4 items-center justify-between gap-4 border-b border-[var(--pg-border)] bg-[var(--pg-canvas)]/88 backdrop-blur-md sticky top-0 z-20">
          <nav aria-label="Breadcrumb" className="flex items-center gap-1.5 text-[13px] min-w-0">
            {breadcrumbs.map((crumb, idx) => {
              const isLast = idx === breadcrumbs.length - 1;
              return (
                <React.Fragment key={`${crumb.label}-${idx}`}>
                  {idx > 0 && <ChevronRight className="w-3.5 h-3.5 text-[var(--pg-text-muted)] shrink-0 opacity-65" />}
                  {crumb.onClick && !isLast ? (
                    <button
                      type="button"
                      onClick={crumb.onClick}
                      className="pg-tactile-subtle text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] whitespace-nowrap rounded px-1 -mx-1"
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

          {/* Uniform 28px (h-7) Global Utility Controls + Live Freshness */}
          <div className="flex items-center gap-1.5 shrink-0">
            <button
              type="button"
              onClick={onForceSync}
              title={freshnessTooltip}
              aria-label={freshnessTooltip}
              className={`pg-tactile h-7 px-2.5 rounded-[6px] bg-[var(--pg-surface)] border inline-flex items-center gap-1.5 text-xs font-medium whitespace-nowrap tabular-nums outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)] ${
                isStale
                  ? 'border-[var(--pg-warn-border)] text-[var(--pg-warn)]'
                  : 'border-[var(--pg-border-subtle)] hover:border-[var(--pg-border-strong)]'
              }`}
            >
              <span
                className={`w-1.5 h-1.5 rounded-full shrink-0 ${
                  sseConnected ? 'bg-[var(--pg-ok-solid)] pg-breathe' : 'bg-[var(--pg-warn-solid)]'
                }`}
              />
              <span className={sseConnected && !isStale ? 'text-[var(--pg-ok)]' : 'text-[var(--pg-warn)]'}>
                {sseConnected ? t('layout.live') : t('layout.polling')}
              </span>
              {(isStale || syncing) && (
                <>
                  <span className="text-[var(--pg-text-muted)]">·</span>
                  <span className="text-[11px] font-normal text-[var(--pg-text-secondary)]">{syncAgeText}</span>
                  <RefreshCw className={`w-3 h-3 text-[var(--pg-text-muted)] ${syncing ? 'animate-spin' : ''}`} />
                </>
              )}
            </button>

            <button
              type="button"
              onClick={() => onSelectTab('incidents')}
              aria-label={t('layout.openIncidents')}
              title={t('layout.openIncidents')}
              className={`pg-tactile h-7 px-2.5 rounded-[6px] border text-xs font-medium inline-flex items-center gap-1.5 whitespace-nowrap tabular-nums select-none outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)] ${
                activeIncidentsCount > 0
                  ? criticalIncidentsCount > 0
                    ? 'bg-[var(--pg-danger-soft)] text-[var(--pg-danger)] border-[var(--pg-danger-border)]'
                    : 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)] border-[var(--pg-warn-border)]'
                  : 'border-transparent text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface)]'
              }`}
            >
              <Bell className="w-3.5 h-3.5" />
              <span>{activeIncidentsCount > 99 ? '99+' : activeIncidentsCount}</span>
            </button>

            <Button
              variant="ghost"
              size="sm"
              icon={<FileBarChart2 className="w-3.5 h-3.5" />}
              onClick={onExportReport}
            >
              {t('layout.exportReport')}
            </Button>
          </div>
        </header>

        <main className="relative z-10 flex-1 px-4 sm:px-5 lg:px-6 pt-4 pb-24 md:pb-4 max-w-[1280px] w-full mx-auto">
          <div key={routeTransitionKey} className="pg-page-enter">
            {children}
          </div>
        </main>
      </div>

      {/* Mobile (<768px) Frosted Bottom Tab Dock */}
      <nav
        aria-label="Mobile Navigation"
        className="md:hidden fixed inset-x-0 bottom-0 z-40 border-t border-[var(--pg-glass-border)] bg-[var(--pg-sidebar)]/92 backdrop-blur-xl pb-[env(safe-area-inset-bottom)] shadow-lg"
      >
        <div
          className="grid items-stretch h-[56px] px-1"
          style={{ gridTemplateColumns: `repeat(${mobileDockItems.length}, minmax(0, 1fr))` }}
        >
          {mobileDockItems.map((item) => {
            const Icon = item.icon;
            const active = activeTab === item.id;
            const dotTone = getItemDotTone(item);
            return (
              <button
                key={item.id}
                type="button"
                aria-label={item.label}
                aria-current={active ? 'page' : undefined}
                onClick={() => onSelectTab(item.id)}
                className={`pg-tactile-subtle relative flex flex-col items-center justify-center gap-0.5 select-none outline-none ${
                  active ? 'text-[var(--pg-accent)]' : 'text-[var(--pg-text-muted)]'
                }`}
              >
                {active && (
                  <span
                    aria-hidden="true"
                    className="absolute top-0 left-1/2 -translate-x-1/2 w-6 h-[2px] rounded-b-full bg-[var(--pg-accent)]"
                  />
                )}
                <span className="relative flex items-center justify-center">
                  <Icon className="w-4.5 h-4.5" />
                  {dotTone && (
                    <span
                      aria-hidden="true"
                      className={`absolute -top-0.5 -right-1.5 w-2 h-2 rounded-full ring-2 ring-[var(--pg-sidebar)] ${dotTone}`}
                    />
                  )}
                </span>
                <span className={`text-[10.5px] leading-tight truncate max-w-full px-0.5 ${active ? 'font-semibold text-[var(--pg-text)]' : 'font-normal'}`}>
                  {item.shortLabel}
                </span>
              </button>
            );
          })}
        </div>
      </nav>

      {showSettings && (
        <SettingsModal
          theme={theme}
          onToggleTheme={onToggleTheme}
          motionMode={motionMode}
          onChangeMotionMode={onChangeMotionMode}
          onClose={() => setShowSettings(false)}
        />
      )}
    </div>
  );
}
