import { useEffect, useMemo, useState } from 'react';
import { formatBytesRate } from '../api/client';
import { useI18n } from '../i18n';
import type { HostOverview, Incident, MonitorListItem } from '../types/monitor';

type NodeHealth = 'ok' | 'warn' | 'danger' | 'paused';

interface TopoNode {
  id: string;
  title: string;
  fullTitle: string;
  line1: string;
  line2: string;
  health: NodeHealth;
  dashed?: boolean;
  onClick?: () => void;
}

interface PositionedNode extends TopoNode {
  x: number;
  y: number;
  w: number;
  h: number;
}

interface EdgeDef {
  id: string;
  x1: number;
  y1: number;
  x2: number;
  y2: number;
  health: NodeHealth;
  dashed?: boolean;
  dur: number;
  delay: number;
}

interface TopologyStripProps {
  networkDevices: HostOverview[];
  serverHosts: HostOverview[];
  monitors: MonitorListItem[];
  activeIncidents: Incident[];
  onSelectHost: (id: string) => void;
  onSelectNetwork: (id: string) => void;
  onSelectMonitor: (id: string) => void;
  onNavigateTab: (tab: 'hosts' | 'network' | 'monitors') => void;
  onAddMonitor: () => void;
}

function clipText(str: string, maxUnits: number): string {
  let units = 0;
  let out = '';
  for (const ch of str) {
    const code = ch.codePointAt(0) ?? 0;
    const w = code > 0x2e7f ? 1.8 : 1;
    if (units + w > maxUnits) return `${out.trimEnd()}…`;
    out += ch;
    units += w;
  }
  return out;
}

function healthColor(h: NodeHealth): string {
  if (h === 'danger') return 'var(--pg-danger-solid)';
  if (h === 'warn') return 'var(--pg-warn-solid)';
  if (h === 'paused') return 'var(--pg-text-muted)';
  return 'var(--pg-ok-solid)';
}

function healthStroke(h: NodeHealth): string {
  if (h === 'danger') return 'var(--pg-danger-border)';
  if (h === 'warn') return 'var(--pg-warn-border)';
  if (h === 'paused') return 'var(--pg-border)';
  return 'var(--pg-border)';
}

function edgeStroke(h: NodeHealth): string {
  if (h === 'danger') return 'var(--pg-danger)';
  if (h === 'warn') return 'var(--pg-warn)';
  if (h === 'paused') return 'var(--pg-border-strong)';
  return 'var(--pg-border-strong)';
}

function resolveRole(h: HostOverview): 'gateway' | 'ap' | 'generic' {
  const r = (h.router?.role || h.config.router_role || '').toLowerCase();
  if (r === 'gateway') return 'gateway';
  if (r === 'ap') return 'ap';
  return 'generic';
}

function bezierPath(x1: number, y1: number, x2: number, y2: number): string {
  const dx = Math.max(18, (x2 - x1) * 0.52);
  return `M ${x1} ${y1} C ${x1 + dx} ${y1}, ${x2 - dx} ${y2}, ${x2} ${y2}`;
}

export function TopologyStrip({
  networkDevices,
  serverHosts,
  monitors,
  activeIncidents,
  onSelectHost,
  onSelectNetwork,
  onSelectMonitor,
  onNavigateTab,
  onAddMonitor,
}: TopologyStripProps) {
  const { t, statusLabel } = useI18n();
  const [hoveredId, setHoveredId] = useState<string | null>(null);
  const [reducedMotion, setReducedMotion] = useState(false);

  useEffect(() => {
    const mq = window.matchMedia('(prefers-reduced-motion: reduce)');
    setReducedMotion(mq.matches);
    const handler = (e: MediaQueryListEvent) => setReducedMotion(e.matches);
    mq.addEventListener('change', handler);
    return () => mq.removeEventListener('change', handler);
  }, []);

  const activeByEntity = useMemo(() => {
    const map = new Map<string, 'critical' | 'warning'>();
    for (const inc of activeIncidents) {
      const entityKey = inc.entity_type === 'container' ? inc.entity_id.split(':')[0] : inc.entity_id;
      const prev = map.get(entityKey);
      if (inc.severity === 'critical' || !prev) {
        map.set(entityKey, inc.severity);
      }
    }
    return map;
  }, [activeIncidents]);

  const layout = useMemo(() => {
    const gateways = networkDevices.filter((d) => resolveRole(d) !== 'ap');
    const aps = networkDevices.filter((d) => resolveRole(d) === 'ap');
    const hasNet = gateways.length > 0 || aps.length > 0;
    const hasAnything = hasNet || serverHosts.length > 0 || monitors.length > 0;
    if (!hasAnything) return null;

    // Helper to derive visual health for a host/router
    const hostHealth = (h: HostOverview): NodeHealth => {
      const incSev = activeByEntity.get(h.id);
      if (h.status === 'offline' || incSev === 'critical') return 'danger';
      if (h.status === 'pending') return 'paused';
      if (
        h.health === 'warning' ||
        incSev === 'warning' ||
        (h.router?.has_campus_guards && !h.router.guards_ok) ||
        (h.containers_total > 0 && h.containers_running < h.containers_total)
      ) {
        return 'warn';
      }
      return 'ok';
    };

    // Col 0: Ingress / WAN node
    const primaryGw = gateways[0];
    let guardOk = 0;
    let guardTotal = 0;
    let hasGuards = false;
    let rxBps = 0;
    let txBps = 0;
    if (primaryGw) {
      if (primaryGw.latest) {
        rxBps = primaryGw.latest.net_rx_bps;
        txBps = primaryGw.latest.net_tx_bps;
      }
      const r = primaryGw.router;
      if (r?.has_campus_guards) {
        hasGuards = true;
        const checks = [r.ua3f_up, r.ttl_hl_128_ok, r.wan6_keepalive_ok, r.campus_auth_ok].filter((v) => v >= 0);
        guardTotal = checks.length;
        guardOk = checks.filter((v) => v === 1).length;
      }
    } else if (serverHosts.length > 0) {
      for (const h of serverHosts) {
        if (h.latest) {
          rxBps += h.latest.net_rx_bps;
          txBps += h.latest.net_tx_bps;
        }
      }
    }

    const wanHealth: NodeHealth = primaryGw
      ? primaryGw.status === 'offline'
        ? 'danger'
        : hasGuards && guardOk < guardTotal
          ? 'warn'
          : 'ok'
      : 'ok';

    const wanNode: TopoNode = {
      id: 'wan',
      title: hasGuards ? t('overview.topo.wanCampus') : t('overview.topo.wanGeneric'),
      fullTitle: hasGuards ? t('overview.topo.wanCampus') : t('overview.topo.wanGeneric'),
      line1: `↓${formatBytesRate(rxBps)} ↑${formatBytesRate(txBps)}`,
      line2: hasGuards
        ? guardOk === guardTotal
          ? t('overview.topo.guardOk', { ok: guardOk, total: guardTotal })
          : t('overview.topo.guardBad', { ok: guardOk, total: guardTotal })
        : primaryGw?.config.wan_interface || statusLabel(primaryGw?.status || 'online'),
      health: wanHealth,
      onClick: primaryGw ? () => onSelectNetwork(primaryGw.id) : () => onNavigateTab('hosts'),
    };

    // Col 1: Gateways (up to 2)
    const gwNodes: TopoNode[] = gateways.slice(0, 2).map((gw) => ({
      id: `gw-${gw.id}`,
      title: clipText(gw.name, 23),
      fullTitle: gw.name,
      line1: gw.ip_addrs[0] || gw.hostname || statusLabel(gw.status),
      line2:
        gw.status !== 'online'
          ? statusLabel(gw.status)
          : gw.router && gw.router.conntrack_limit > 0
            ? `CT ${gw.router.conntrack_entries.toLocaleString()} · SI ${gw.router.cpu_softirq_pct.toFixed(1)}%`
            : `CPU ${(gw.latest?.cpu_pct ?? 0).toFixed(1)}%`,
      health: hostHealth(gw),
      onClick: () => onSelectNetwork(gw.id),
    }));
    if (gateways.length > 2) {
      gwNodes.push({
        id: 'gw-more',
        title: t('overview.topo.more', { n: gateways.length - 2 }),
        fullTitle: t('overview.topo.more', { n: gateways.length - 2 }),
        line1: t('nav.network'),
        line2: `${gateways.length} total`,
        health: 'ok',
        onClick: () => onNavigateTab('network'),
      });
    }

    // Col 2: Edge — APs on top, Compute hosts on bottom
    const apNodes: TopoNode[] = aps.slice(0, 2).map((ap) => ({
      id: `ap-${ap.id}`,
      title: clipText(ap.name, 20),
      fullTitle: ap.name,
      line1: ap.ip_addrs[0] || ap.hostname || statusLabel(ap.status),
      line2:
        ap.status !== 'online'
          ? statusLabel(ap.status)
          : ap.router
            ? `${t('overview.layer.wifiClients', { n: ap.router.wifi_clients_count })} · 5G`
            : `CPU ${(ap.latest?.cpu_pct ?? 0).toFixed(1)}%`,
      health: hostHealth(ap),
      onClick: () => onSelectNetwork(ap.id),
    }));

    const maxHostNodes = apNodes.length > 0 ? 2 : 3;
    const hostNodes: TopoNode[] = serverHosts.slice(0, maxHostNodes).map((h) => {
      const ctStr =
        h.containers_total > 0
          ? `Docker ${h.containers_running}/${h.containers_total}`
          : h.ip_addrs[0] || h.platform || statusLabel(h.status);
      return {
        id: `host-${h.id}`,
        title: clipText(h.name, 17),
        fullTitle: h.name,
        line1:
          h.status === 'online' && h.latest
            ? `CPU ${h.latest.cpu_pct.toFixed(1)}% · Mem ${h.latest.mem_pct.toFixed(0)}%`
            : statusLabel(h.status),
        line2: ctStr,
        health: hostHealth(h),
        onClick: () => onSelectHost(h.id),
      };
    });
    if (serverHosts.length > maxHostNodes) {
      hostNodes.push({
        id: 'host-more',
        title: t('overview.topo.more', { n: serverHosts.length - maxHostNodes }),
        fullTitle: t('overview.topo.more', { n: serverHosts.length - maxHostNodes }),
        line1: t('nav.hosts'),
        line2: `${serverHosts.length} total`,
        health: 'ok',
        onClick: () => onNavigateTab('hosts'),
      });
    }

    // Col 3: Probes (up to 2, or add-probe prompt)
    const probeNodes: TopoNode[] = monitors.slice(0, 2).map((m) => {
      const incSev = activeByEntity.get(m.id);
      const h: NodeHealth =
        !m.enabled || m.status === 'paused'
          ? 'paused'
          : m.status === 'down' || incSev === 'critical'
            ? 'danger'
            : m.status === 'degraded' || incSev === 'warning'
              ? 'warn'
              : m.status === 'pending'
                ? 'paused'
                : 'ok';
      const tlsLine =
        m.tls_expiry_at > 0
          ? t('overview.layer.tlsDays', { days: m.tls_days_left })
          : m.type.toUpperCase();
      return {
        id: `mon-${m.id}`,
        title: clipText(m.name, 13),
        fullTitle: `${m.name} (${m.target})`,
        line1:
          h === 'paused'
            ? statusLabel('paused')
            : m.last_latency_ms > 0
              ? `${m.last_latency_ms} ms`
              : statusLabel(m.status),
        line2: tlsLine,
        health: h,
        dashed: h === 'paused',
        onClick: () => onSelectMonitor(m.id),
      };
    });
    if (monitors.length > 2) {
      probeNodes.push({
        id: 'mon-more',
        title: t('overview.topo.more', { n: monitors.length - 2 }),
        fullTitle: t('overview.topo.more', { n: monitors.length - 2 }),
        line1: t('nav.monitors'),
        line2: `${monitors.length} total`,
        health: 'ok',
        onClick: () => onNavigateTab('monitors'),
      });
    } else if (monitors.length === 0) {
      probeNodes.push({
        id: 'mon-add',
        title: `+ ${t('overview.topo.addProbe')}`,
        fullTitle: t('overview.topo.addProbe'),
        line1: 'HTTP / TCP / TLS',
        line2: t('nav.monitors'),
        health: 'paused',
        dashed: true,
        onClick: onAddMonitor,
      });
    }

    // Dynamic vertical coordinate placement in viewBox 680 x H
    const edgeNodes = [...apNodes, ...hostNodes];
    const maxColItems = Math.max(1, gwNodes.length, edgeNodes.length, probeNodes.length);
    const nodeH = maxColItems >= 3 ? 58 : 66;
    const gapY = maxColItems >= 3 ? 12 : 20;
    const topPad = 34;
    const bottomPad = 16;
    const contentH = maxColItems * nodeH + (maxColItems - 1) * gapY;
    const svgH = Math.max(226, topPad + contentH + bottomPad);
    const usableH = svgH - topPad - bottomPad;

    const placeCol = (items: TopoNode[], x: number, w: number): PositionedNode[] => {
      if (items.length === 0) return [];
      const stackH = items.length * nodeH + (items.length - 1) * gapY;
      const startY = topPad + (usableH - stackH) / 2;
      return items.map((item, idx) => ({
        ...item,
        x,
        y: startY + idx * (nodeH + gapY),
        w,
        h: nodeH,
      }));
    };

    const hasGwCol = gwNodes.length > 0;
    const colPositions = hasGwCol
      ? { wan: { x: 6, w: 152 }, gw: { x: 180, w: 174 }, edge: { x: 376, w: 162 }, probe: { x: 560, w: 114 } }
      : { wan: { x: 16, w: 176 }, gw: { x: 0, w: 0 }, edge: { x: 238, w: 224 }, probe: { x: 504, w: 156 } };

    const posWan = placeCol([wanNode], colPositions.wan.x, colPositions.wan.w);
    const posGw = hasGwCol ? placeCol(gwNodes, colPositions.gw.x, colPositions.gw.w) : [];
    const posEdge = placeCol(edgeNodes, colPositions.edge.x, colPositions.edge.w);
    const posProbes = placeCol(probeNodes, colPositions.probe.x, colPositions.probe.w);

    const posAps = posEdge.filter((n) => n.id.startsWith('ap-'));
    const posHosts = posEdge.filter((n) => n.id.startsWith('host-'));

    // Build edges
    const edges: EdgeDef[] = [];
    const addEdge = (a: PositionedNode, b: PositionedNode, dur: number, delay: number) => {
      const h: NodeHealth =
        a.health === 'danger' || b.health === 'danger'
          ? 'danger'
          : a.health === 'warn' || b.health === 'warn'
            ? 'warn'
            : a.health === 'paused' || b.health === 'paused'
              ? 'paused'
              : 'ok';
      edges.push({
        id: `${a.id}->${b.id}`,
        x1: a.x + a.w,
        y1: a.y + a.h / 2,
        x2: b.x,
        y2: b.y + b.h / 2,
        health: h,
        dashed: h === 'paused' || h === 'danger' || b.dashed,
        dur,
        delay,
      });
    };

    if (posGw.length > 0) {
      for (const gw of posGw) {
        addEdge(posWan[0], gw, 3.6, 0);
      }
      const rootGw = posGw[0];
      posAps.forEach((ap, i) => addEdge(rootGw, ap, 4.1, 0.6 + i * 0.4));
      posHosts.forEach((host, i) => addEdge(rootGw, host, 3.8, 1.0 + i * 0.4));
    } else {
      posEdge.forEach((node, i) => addEdge(posWan[0], node, 3.8, 0.3 + i * 0.4));
    }

    const probeSources = posHosts.length > 0 ? [posHosts[0]] : posGw.length > 0 ? [posGw[0]] : posWan;
    if (probeSources.length > 0) {
      posProbes.forEach((p, i) => addEdge(probeSources[0], p, 4.4, 1.4 + i * 0.5));
    }

    const colHeaders = hasGwCol
      ? [
          { label: t('overview.topo.colIngress'), x: colPositions.wan.x },
          { label: t('overview.topo.colNetwork'), x: colPositions.gw.x },
          { label: t('overview.topo.colEdge'), x: colPositions.edge.x },
          { label: t('overview.topo.colService'), x: colPositions.probe.x },
        ]
      : [
          { label: t('overview.topo.colIngress'), x: colPositions.wan.x },
          { label: t('overview.topo.colEdge'), x: colPositions.edge.x },
          { label: t('overview.topo.colService'), x: colPositions.probe.x },
        ];

    const mobileStages = [
      { label: t('overview.topo.colIngress'), items: [wanNode] },
      ...(gwNodes.length > 0 ? [{ label: t('overview.topo.colNetwork'), items: gwNodes }] : []),
      ...(edgeNodes.length > 0 ? [{ label: t('overview.topo.colEdge'), items: edgeNodes }] : []),
      ...(probeNodes.length > 0 ? [{ label: t('overview.topo.colService'), items: probeNodes }] : []),
    ];

    return {
      svgW: 680,
      svgH,
      nodes: [...posWan, ...posGw, ...posEdge, ...posProbes],
      edges,
      colHeaders,
      mobileStages,
    };
  }, [networkDevices, serverHosts, monitors, activeByEntity, t, statusLabel, onSelectHost, onSelectNetwork, onSelectMonitor, onNavigateTab, onAddMonitor]);

  if (!layout) {
    return (
      <div className="py-12 text-center text-xs text-[var(--pg-text-muted)]">
        {t('overview.topo.noNodes')}
      </div>
    );
  }

  return (
    <div className="w-full overflow-hidden">
      {/* Mobile (<640px) High-Legibility Vertical Request-Path Flow */}
      <div className="sm:hidden space-y-2.5">
        {layout.mobileStages.map((stage, sIdx) => (
          <div key={stage.label} className="space-y-1.5">
            {sIdx > 0 && (
              <div className="flex items-center gap-2 pl-3" aria-hidden="true">
                <div className="w-px h-2.5 bg-[var(--pg-border-strong)]" />
              </div>
            )}
            <div className="text-[10px] font-semibold uppercase tracking-wider text-[var(--pg-text-muted)] px-1">
              {stage.label}
            </div>
            <div className={`grid gap-2 ${stage.items.length > 1 ? 'grid-cols-1 xs:grid-cols-2' : 'grid-cols-1'}`}>
              {stage.items.map((node) => {
                const dotColor = healthColor(node.health);
                return (
                  <button
                    key={node.id}
                    type="button"
                    onClick={node.onClick}
                    className={`pg-tactile-subtle w-full text-left rounded-xl px-3 py-2.5 bg-[var(--pg-surface-elevated)]/85 border flex items-center justify-between gap-2.5 ${
                      node.dashed ? 'border-dashed' : ''
                    }`}
                    style={{ borderColor: healthStroke(node.health) }}
                  >
                    <div className="min-w-0 flex-1">
                      <div className="flex items-center gap-2 min-w-0">
                        <span
                          className="w-2 h-2 rounded-full shrink-0"
                          style={{ backgroundColor: dotColor }}
                        />
                        <span className="text-xs font-semibold text-[var(--pg-text)] truncate">
                          {node.fullTitle}
                        </span>
                      </div>
                      <div className="text-[11px] font-mono text-[var(--pg-text-secondary)] truncate mt-0.5 pl-4">
                        {node.line1}
                      </div>
                    </div>
                    <div className="text-[10.5px] font-mono text-[var(--pg-text-muted)] shrink-0 text-right max-w-[116px] truncate">
                      {node.line2}
                    </div>
                  </button>
                );
              })}
            </div>
          </div>
        ))}
      </div>

      {/* Tablet & Desktop (>=640px) Interactive 4-Column Bezier Pulse Topology */}
      <svg
        viewBox={`0 0 ${layout.svgW} ${layout.svgH}`}
        className="hidden sm:block w-full h-auto select-none"
        role="img"
        aria-label={t('overview.topo.title')}
      >
        {/* Subtle column headers */}
        {layout.colHeaders.map((ch) => (
          <text
            key={ch.label}
            x={ch.x + 2}
            y={17}
            fontSize={9.5}
            fontWeight={600}
            letterSpacing="0.06em"
            fill="var(--pg-text-muted)"
          >
            {ch.label}
          </text>
        ))}

        {/* Bezier connectors + subtle data-flow pulses */}
        {layout.edges.map((e) => {
          const d = bezierPath(e.x1, e.y1, e.x2, e.y2);
          const animatePacket = !reducedMotion && !e.dashed && e.health === 'ok';
          return (
            <g key={e.id}>
              <path
                d={d}
                fill="none"
                stroke={edgeStroke(e.health)}
                strokeWidth={e.health === 'danger' ? 1.75 : 1.4}
                strokeOpacity={e.dashed ? 0.55 : 0.72}
                strokeDasharray={e.dashed ? '4 4' : undefined}
              />
              {animatePacket && (
                <circle r={2.5} fill="var(--pg-accent)" opacity={0.85}>
                  <animateMotion dur={`${e.dur}s`} begin={`${e.delay}s`} repeatCount="indefinite" path={d} />
                </circle>
              )}
            </g>
          );
        })}

        {/* Interactive nodes */}
        {layout.nodes.map((node) => {
          const isHover = hoveredId === node.id;
          const dotColor = healthColor(node.health);
          const borderColor = isHover ? 'var(--pg-accent)' : healthStroke(node.health);
          const isCompact = node.h <= 60;
          return (
            <g
              key={node.id}
              role={node.onClick ? 'button' : undefined}
              tabIndex={node.onClick ? 0 : undefined}
              onClick={node.onClick}
              onKeyDown={(ev) => {
                if ((ev.key === 'Enter' || ev.key === ' ') && node.onClick) {
                  ev.preventDefault();
                  node.onClick();
                }
              }}
              onMouseEnter={() => setHoveredId(node.id)}
              onMouseLeave={() => setHoveredId((cur) => (cur === node.id ? null : cur))}
              style={{ cursor: node.onClick ? 'pointer' : 'default', outline: 'none' }}
            >
              <title>{`${node.fullTitle}\n${node.line1}\n${node.line2}`}</title>
              <rect
                x={node.x}
                y={node.y}
                width={node.w}
                height={node.h}
                rx={12}
                fill={isHover ? 'var(--pg-surface-hover)' : 'var(--pg-surface-elevated)'}
                stroke={borderColor}
                strokeWidth={isHover ? 1.5 : 1}
                strokeDasharray={node.dashed ? '4 3' : undefined}
              />
              {/* Status indicator dot */}
              <circle cx={node.x + 13} cy={node.y + (isCompact ? 16 : 18)} r={3.6} fill={dotColor} />
              {/* Node title */}
              <text
                x={node.x + 22}
                y={node.y + (isCompact ? 20 : 22)}
                fontSize={11}
                fontWeight={600}
                fill="var(--pg-text)"
              >
                {node.title}
              </text>
              {/* Primary live metric */}
              <text
                x={node.x + 11}
                y={node.y + (isCompact ? 36 : 41)}
                fontSize={9.8}
                fontFamily="ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace"
                fill="var(--pg-text-secondary)"
              >
                {clipText(node.line1, Math.floor((node.w - 16) / 5.9))}
              </text>
              {/* Secondary context metric */}
              <text
                x={node.x + 11}
                y={node.y + (isCompact ? 50 : 56)}
                fontSize={9.6}
                fill="var(--pg-text-muted)"
              >
                {clipText(node.line2, Math.floor((node.w - 16) / 5.9))}
              </text>
            </g>
          );
        })}
      </svg>
    </div>
  );
}
