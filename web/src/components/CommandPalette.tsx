import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  AlertTriangle,
  Bell,
  Globe,
  LayoutDashboard,
  Router,
  Search,
  Server,
  X,
} from 'lucide-react';
import { useI18n } from '../i18n';
import { localizeIncidentText } from '../i18n/incidentText';
import type { HostOverview, Incident, MonitorListItem } from '../types/monitor';
import type { NavTab } from './Layout';

interface CommandItem {
  id: string;
  group: 'pages' | 'incidents' | 'network' | 'hosts' | 'monitors';
  label: string;
  sub?: string;
  keywords: string;
  icon: React.ReactNode;
  statusDot?: 'ok' | 'warn' | 'danger' | 'muted';
  onSelect: () => void;
}

interface CommandPaletteProps {
  open: boolean;
  onClose: () => void;
  serverHosts: HostOverview[];
  networkDevices: HostOverview[];
  monitors: MonitorListItem[];
  activeIncidents: Incident[];
  networkDeviceIds: Set<string>;
  onSelectTab: (tab: NavTab) => void;
  onSelectHost: (id: string) => void;
  onSelectNetwork: (id: string) => void;
  onSelectMonitor: (id: string) => void;
  onSelectIncident: (id: string) => void;
}

export function CommandPalette({
  open,
  onClose,
  serverHosts,
  networkDevices,
  monitors,
  activeIncidents,
  networkDeviceIds,
  onSelectTab,
  onSelectHost,
  onSelectNetwork,
  onSelectMonitor,
  onSelectIncident,
}: CommandPaletteProps) {
  const { locale, t, statusLabel } = useI18n();
  const [query, setQuery] = useState('');
  const [activeIndex, setActiveIndex] = useState(0);
  const inputRef = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (!open) return;
    setQuery('');
    setActiveIndex(0);
    window.setTimeout(() => inputRef.current?.focus(), 20);
  }, [open]);

  const allItems = useMemo<CommandItem[]>(() => {
    const items: CommandItem[] = [
      {
        id: 'page-overview',
        group: 'pages',
        label: t('nav.overview'),
        sub: t('page.sub.overview'),
        keywords: 'overview home dashboard 总览 首页 拓扑',
        icon: <LayoutDashboard className="w-3.5 h-3.5" />,
        onSelect: () => onSelectTab('overview'),
      },
      {
        id: 'page-hosts',
        group: 'pages',
        label: t('nav.hosts'),
        sub: t('page.sub.hosts'),
        keywords: 'hosts servers docker containers 主机 容器 服务器',
        icon: <Server className="w-3.5 h-3.5" />,
        onSelect: () => onSelectTab('hosts'),
      },
      {
        id: 'page-network',
        group: 'pages',
        label: t('nav.network'),
        sub: t('page.sub.network'),
        keywords: 'network router gateway ap wifi openwrt 网络 路由 网关',
        icon: <Router className="w-3.5 h-3.5" />,
        onSelect: () => onSelectTab('network'),
      },
      {
        id: 'page-monitors',
        group: 'pages',
        label: t('nav.monitors'),
        sub: t('page.sub.monitors'),
        keywords: 'monitors uptime ssl tls http tcp 站点 拨测 证书',
        icon: <Globe className="w-3.5 h-3.5" />,
        onSelect: () => onSelectTab('monitors'),
      },
      {
        id: 'page-incidents',
        group: 'pages',
        label: t('nav.incidents'),
        sub: t('page.sub.incidents'),
        keywords: 'incidents alerts rules channels silences 告警 规则 通知 静音',
        icon: <Bell className="w-3.5 h-3.5" />,
        onSelect: () => onSelectTab('incidents'),
      },
    ];

    for (const inc of activeIncidents) {
      const isNet = inc.entity_type === 'host' && networkDeviceIds.has(inc.entity_id);
      const loc = localizeIncidentText(inc, locale, isNet);
      items.push({
        id: `inc-${inc.id}`,
        group: 'incidents',
        label: loc.title,
        sub: inc.entity_name,
        keywords: `${loc.title} ${inc.entity_name} ${loc.summary} alert 告警`,
        icon: <AlertTriangle className="w-3.5 h-3.5 text-[var(--pg-danger)]" />,
        statusDot: inc.severity === 'critical' ? 'danger' : 'warn',
        onSelect: () => onSelectIncident(inc.id),
      });
    }

    for (const d of networkDevices) {
      items.push({
        id: `net-${d.id}`,
        group: 'network',
        label: d.name,
        sub: d.ip_addrs[0] || d.hostname || statusLabel(d.status),
        keywords: `${d.name} ${d.hostname} ${d.ip_addrs.join(' ')} ${d.tags.join(' ')} router gateway ap 路由`,
        icon: <Router className="w-3.5 h-3.5" />,
        statusDot: d.status === 'offline' ? 'danger' : d.health === 'warning' ? 'warn' : 'ok',
        onSelect: () => onSelectNetwork(d.id),
      });
    }

    for (const h of serverHosts) {
      items.push({
        id: `host-${h.id}`,
        group: 'hosts',
        label: h.name,
        sub: `${h.ip_addrs[0] || h.hostname || ''}${h.containers_total > 0 ? ` · Docker ${h.containers_running}/${h.containers_total}` : ''}`,
        keywords: `${h.name} ${h.hostname} ${h.platform} ${h.ip_addrs.join(' ')} ${h.tags.join(' ')} host 主机`,
        icon: <Server className="w-3.5 h-3.5" />,
        statusDot: h.status === 'offline' ? 'danger' : h.health === 'warning' ? 'warn' : 'ok',
        onSelect: () => onSelectHost(h.id),
      });
    }

    for (const m of monitors) {
      items.push({
        id: `mon-${m.id}`,
        group: 'monitors',
        label: m.name,
        sub: m.target,
        keywords: `${m.name} ${m.target} ${m.group_name} ${m.type} monitor probe 拨测`,
        icon: <Globe className="w-3.5 h-3.5" />,
        statusDot:
          !m.enabled || m.status === 'paused'
            ? 'muted'
            : m.status === 'down'
              ? 'danger'
              : m.status === 'degraded'
                ? 'warn'
                : 'ok',
        onSelect: () => onSelectMonitor(m.id),
      });
    }

    return items;
  }, [
    t,
    locale,
    statusLabel,
    activeIncidents,
    networkDeviceIds,
    networkDevices,
    serverHosts,
    monitors,
    onSelectTab,
    onSelectIncident,
    onSelectNetwork,
    onSelectHost,
    onSelectMonitor,
  ]);

  const filtered = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return allItems;
    return allItems.filter(
      (it) =>
        it.label.toLowerCase().includes(q) ||
        (it.sub && it.sub.toLowerCase().includes(q)) ||
        it.keywords.toLowerCase().includes(q),
    );
  }, [allItems, query]);

  useEffect(() => {
    setActiveIndex(0);
  }, [query]);

  useEffect(() => {
    if (!open) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.preventDefault();
        onClose();
      } else if (e.key === 'ArrowDown') {
        e.preventDefault();
        setActiveIndex((i) => (filtered.length > 0 ? (i + 1) % filtered.length : 0));
      } else if (e.key === 'ArrowUp') {
        e.preventDefault();
        setActiveIndex((i) => (filtered.length > 0 ? (i - 1 + filtered.length) % filtered.length : 0));
      } else if (e.key === 'Enter' && filtered[activeIndex]) {
        e.preventDefault();
        filtered[activeIndex].onSelect();
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [open, filtered, activeIndex, onClose]);

  if (!open) return null;

  const groupLabels: Record<CommandItem['group'], string> = {
    pages: t('cmd.group.pages'),
    incidents: t('cmd.group.incidents'),
    network: t('cmd.group.network'),
    hosts: t('cmd.group.hosts'),
    monitors: t('cmd.group.monitors'),
  };

  const groupOrder: CommandItem['group'][] = ['incidents', 'network', 'hosts', 'monitors', 'pages'];
  const indexMap = new Map<string, number>();
  filtered.forEach((it, idx) => indexMap.set(it.id, idx));

  return (
    <div
      role="dialog"
      aria-modal="true"
      aria-label={t('cmd.quickSearch')}
      className="fixed inset-0 z-50 flex items-start justify-center pt-[6vh] sm:pt-[12vh] bg-[var(--pg-scrim)] backdrop-blur-xs p-3 sm:p-4"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div className="pg-card pg-pop-enter w-full max-w-lg rounded-2xl shadow-2xl overflow-hidden flex flex-col max-h-[82dvh] sm:max-h-[70vh]">
        <div className="px-4 py-3 border-b border-[var(--pg-border-subtle)] flex items-center gap-2.5">
          <Search className="w-4 h-4 text-[var(--pg-text-muted)] shrink-0" />
          <input
            ref={inputRef}
            type="text"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={t('cmd.placeholder')}
            className="flex-1 bg-transparent text-sm text-[var(--pg-text)] placeholder:text-[var(--pg-text-muted)] outline-none"
          />
          {query && (
            <button
              type="button"
              onClick={() => setQuery('')}
              aria-label={t('common.clear')}
              className="p-1 rounded text-[var(--pg-text-muted)] hover:text-[var(--pg-text)]"
            >
              <X className="w-3.5 h-3.5" />
            </button>
          )}
          <kbd className="text-[10px] font-mono px-1.5 py-0.5 rounded border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)] text-[var(--pg-text-muted)]">
            Esc
          </kbd>
        </div>

        <div className="flex-1 overflow-y-auto p-2 space-y-2">
          {filtered.length === 0 ? (
            <div className="py-10 text-center text-xs text-[var(--pg-text-muted)]">{t('cmd.empty')}</div>
          ) : (
            groupOrder.map((grp) => {
              const items = filtered.filter((it) => it.group === grp);
              if (items.length === 0) return null;
              return (
                <div key={grp}>
                  <div className="px-2.5 py-1 text-[10.5px] font-medium uppercase tracking-wider text-[var(--pg-text-muted)]">
                    {groupLabels[grp]}
                  </div>
                  <div className="space-y-0.5">
                    {items.map((item) => {
                      const idx = indexMap.get(item.id) ?? 0;
                      const active = idx === activeIndex;
                      return (
                        <button
                          key={item.id}
                          type="button"
                          onMouseEnter={() => setActiveIndex(idx)}
                          onClick={() => {
                            item.onSelect();
                            onClose();
                          }}
                          className={`w-full px-2.5 py-2 rounded-[6px] text-left flex items-center justify-between gap-2.5 transition-colors duration-100 ${
                            active
                              ? 'bg-[var(--pg-accent-soft)] text-[var(--pg-text)]'
                              : 'text-[var(--pg-text-secondary)] hover:bg-[var(--pg-surface-hover)]'
                          }`}
                        >
                          <span className="flex items-center gap-2.5 min-w-0">
                            <span className="text-[var(--pg-text-muted)] shrink-0">{item.icon}</span>
                            <span className="min-w-0">
                              <span className="block text-xs font-medium text-[var(--pg-text)] truncate">
                                {item.label}
                              </span>
                              {item.sub && (
                                <span className="block text-[11px] text-[var(--pg-text-muted)] truncate">
                                  {item.sub}
                                </span>
                              )}
                            </span>
                          </span>
                          {item.statusDot && (
                            <span
                              className={`w-2 h-2 rounded-full shrink-0 ${
                                item.statusDot === 'danger'
                                  ? 'bg-[var(--pg-danger-solid)]'
                                  : item.statusDot === 'warn'
                                    ? 'bg-[var(--pg-warn-solid)]'
                                    : item.statusDot === 'ok'
                                      ? 'bg-[var(--pg-ok-solid)]'
                                      : 'bg-[var(--pg-text-muted)]/45'
                              }`}
                            />
                          )}
                        </button>
                      );
                    })}
                  </div>
                </div>
              );
            })
          )}
        </div>

        <div className="px-4 py-2 border-t border-[var(--pg-border-subtle)] bg-[var(--pg-canvas)]/40 text-[11px] text-[var(--pg-text-muted)] flex items-center justify-between">
          <span>{t('cmd.hintNav')}</span>
          <span className="font-mono tabular-nums">{filtered.length}</span>
        </div>
      </div>
    </div>
  );
}
