import type { HostOverview, PromKind } from '../types/monitor';

/**
 * Resolves the effective Prometheus profile for a host, preserving 100% backward
 * compatibility for legacy OpenWrt router targets whose prom_kind is empty.
 */
export function getEffectivePromKind(h: HostOverview | null | undefined): PromKind {
  if (!h || h.config.source_type !== 'prometheus') return '';
  const pk = (h.config.prom_kind ?? '').toLowerCase();
  if (pk === 'node' || pk === 'router' || pk === 'app') return pk;
  if (pk === 'auto') {
    if (h.config.router_role === 'gateway' || h.config.router_role === 'ap') return 'router';
    if (
      h.router &&
      (h.router.role === 'gateway' ||
        h.router.role === 'ap' ||
        h.router.has_campus_guards ||
        h.router.wifi_radio_up >= 0)
    ) {
      return 'router';
    }
    if ((h.config.custom_metrics?.length ?? 0) > 0) return 'app';
    return 'auto';
  }
  // Legacy empty prom_kind: preserve existing OpenWrt router classification.
  return 'router';
}

/**
 * Returns true only for Prometheus network/router targets (gateway / AP / OpenWrt),
 * so Linux node_exporter and custom app /metrics targets live in Hosts & Containers.
 */
export function isNetworkDeviceHost(h: HostOverview | null | undefined): boolean {
  return getEffectivePromKind(h) === 'router';
}

/**
 * Returns true when a host is a Prometheus App / Custom Exporter target.
 */
export function isPromAppHost(h: HostOverview | null | undefined): boolean {
  return getEffectivePromKind(h) === 'app';
}

/**
 * Returns true when a host is a Prometheus Linux / Node Exporter target.
 */
export function isPromNodeHost(h: HostOverview | null | undefined): boolean {
  const k = getEffectivePromKind(h);
  return k === 'node' || k === 'auto';
}
