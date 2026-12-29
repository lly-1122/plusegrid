import { useState } from 'react';
import { formatBitrate, formatBytes, formatBytesRate, formatClock } from '../api/client';
import { useI18n } from '../i18n';
import type { RouterConntrackRecord, RouterSnapshot } from '../types/monitor';

function formatCompactCount(n?: number): string {
  if (!n || n <= 0) return '0';
  if (n >= 1e9) return `${(n / 1e9).toFixed(1)}B`;
  if (n >= 1e6) return `${(n / 1e6).toFixed(1)}M`;
  if (n >= 1e3) return `${(n / 1e3).toFixed(1)}K`;
  return String(n);
}

function signalTone(dbm: number): string {
  if (dbm >= -55) return 'text-[var(--pg-ok)]';
  if (dbm >= -68) return 'text-[var(--pg-text)]';
  if (dbm >= -76) return 'text-[var(--pg-warn)]';
  return 'text-[var(--pg-danger)]';
}

export function RouterGuardStrip({ snapshot }: { snapshot: RouterSnapshot }) {
  const { t } = useI18n();
  const guards = snapshot.payload.campus_guards;
  if (!snapshot.has_campus_guards || !guards) return null;

  const items = [
    {
      key: 'ua3f',
      label: t('router.guard.ua3f'),
      ok: guards.ua3f_up,
      detail: guards.ua3f_up
        ? guards.ua3f_tc_ebpf_up
          ? `${t('router.guard.ok')} · ${t('router.guard.ua3fTc')}`
          : t('router.guard.ok')
        : t('router.guard.degraded'),
    },
    {
      key: 'ttl',
      label: t('router.guard.ttl'),
      ok: guards.ttl_hl_128_ok,
      detail: guards.ttl_hl_128_ok
        ? `${t('router.guard.ok')} · ${formatCompactCount(guards.ttl_rewrite_packets)} / ${formatCompactCount(guards.hl_rewrite_packets)}`
        : t('router.guard.degraded'),
    },
    {
      key: 'wan6',
      label: t('router.guard.wan6'),
      ok: guards.wan6_keepalive_ok,
      detail: guards.wan6_keepalive_ok
        ? t('router.guard.ok')
        : guards.wan6_fail_count > 0
          ? t('router.guard.failCnt', { n: guards.wan6_fail_count })
          : t('router.guard.degraded'),
    },
    {
      key: 'auth',
      label: t('router.guard.auth'),
      ok: guards.campus_auth_ok,
      detail: guards.campus_auth_ok ? t('router.guard.ok') : t('router.guard.degraded'),
    },
  ];

  return (
    <div className="pg-card rounded-2xl overflow-hidden">
      <div className="px-5 py-3 border-b border-[var(--pg-border-subtle)] flex items-center justify-between gap-2">
        <h2 className="text-[13px] font-semibold text-[var(--pg-text)]">
          {t('router.guardsTitle')}
        </h2>
        {snapshot.scrape_error && (
          <span className="text-[11px] text-[var(--pg-danger)] truncate max-w-xs">
            {snapshot.scrape_error}
          </span>
        )}
      </div>
      <div className="grid grid-cols-2 lg:grid-cols-4 divide-y lg:divide-y-0 lg:divide-x divide-[var(--pg-border-subtle)]">
        {items.map((it) => (
          <div key={it.key} className="px-5 py-3.5 flex items-center justify-between gap-3">
            <div className="min-w-0">
              <div className="text-[11px] font-medium text-[var(--pg-text-muted)] truncate">{it.label}</div>
              <div className="mt-1.5 flex items-center gap-2 text-xs font-medium text-[var(--pg-text)] tabular-nums">
                <span
                  className={`w-2 h-2 rounded-full shrink-0 ${
                    it.ok ? 'bg-[var(--pg-ok-solid)]' : 'bg-[var(--pg-danger-solid)]'
                  }`}
                />
                <span className="truncate">{it.detail}</span>
              </div>
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}

export function RouterDevicesTable({ snapshot }: { snapshot: RouterSnapshot }) {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(false);
  const devices = snapshot.payload.devices ?? [];
  const tracked = snapshot.payload.campus_guards?.devices_tracked_count ?? devices.length;
  const visible = expanded ? devices : devices.slice(0, 5);

  return (
    <div className="pg-card rounded-2xl overflow-hidden">
      <div className="px-5 py-3 border-b border-[var(--pg-border-subtle)] flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <h2 className="text-[13px] font-semibold text-[var(--pg-text)]">
            {t('router.devicesTitle')}
          </h2>
          <span className="text-xs text-[var(--pg-text-secondary)] tabular-nums">
            {t('router.devicesCount', { shown: devices.length, tracked })}
          </span>
        </div>
      </div>

      {devices.length === 0 ? (
        <div className="p-8 text-center text-xs text-[var(--pg-text-secondary)]">
          {t('router.devicesEmpty')}
        </div>
      ) : (
        <>
          <div className="overflow-x-auto">
            <table className="w-full text-left border-collapse text-xs">
              <thead>
                <tr className="border-b border-[var(--pg-border-subtle)] text-[11px] font-medium text-[var(--pg-text-muted)] bg-[var(--pg-canvas)]/35">
                  <th className="py-2.5 pl-5 pr-3 whitespace-nowrap">{t('router.col.device')}</th>
                  <th className="py-2.5 px-3 whitespace-nowrap">{t('router.col.ipMac')}</th>
                  <th className="py-2.5 px-3 whitespace-nowrap">{t('router.col.liveRate')}</th>
                  <th className="py-2.5 px-3 text-right whitespace-nowrap">{t('router.col.totalRx')}</th>
                  <th className="py-2.5 px-3 text-right whitespace-nowrap">{t('router.col.totalTx')}</th>
                  <th className="py-2.5 pl-3 pr-5 text-right whitespace-nowrap">{t('router.col.totalTraffic')}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-[var(--pg-border-subtle)]">
                {visible.map((d) => {
                  const total = d.rx_bytes_total + d.tx_bytes_total;
                  return (
                    <tr
                      key={`${d.mac}-${d.ip}`}
                      className="hover:bg-[var(--pg-surface-hover)] transition-colors duration-150"
                    >
                      <td className="py-2.5 pl-5 pr-3 font-medium text-[var(--pg-text)] whitespace-nowrap">
                        {d.name || d.ip || d.mac}
                      </td>
                      <td className="py-2.5 px-3 font-mono text-[11px] text-[var(--pg-text-secondary)] whitespace-nowrap">
                        {d.ip ? `${d.ip}` : '—'}
                        {d.mac && d.mac !== '_other' && d.mac !== d.ip ? ` · ${d.mac}` : ''}
                      </td>
                      <td className="py-2.5 px-3 tabular-nums text-[11px] font-medium whitespace-nowrap">
                        <span className="text-[var(--pg-ok)]">↓ {formatBytesRate(d.rx_bps)}</span>
                        <span className="text-[var(--pg-text-muted)] font-normal"> / </span>
                        <span className="text-[var(--pg-info)]">↑ {formatBytesRate(d.tx_bps)}</span>
                      </td>
                      <td className="py-2.5 px-3 text-right tabular-nums text-[var(--pg-text-secondary)] whitespace-nowrap">
                        {formatBytes(d.rx_bytes_total, 2)}
                      </td>
                      <td className="py-2.5 px-3 text-right tabular-nums text-[var(--pg-text-secondary)] whitespace-nowrap">
                        {formatBytes(d.tx_bytes_total, 2)}
                      </td>
                      <td className="py-2.5 pl-3 pr-5 text-right tabular-nums font-medium text-[var(--pg-text)] whitespace-nowrap">
                        {formatBytes(total, 2)}
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
          {devices.length > 5 && (
            <div className="py-2.5 border-t border-[var(--pg-border-subtle)] flex justify-center">
              <button
                type="button"
                onClick={() => setExpanded((e) => !e)}
                className="px-3.5 py-1 rounded-full border border-[var(--pg-border-strong)] bg-[var(--pg-surface-elevated)] text-[11px] font-medium text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] transition-colors duration-150"
              >
                {expanded ? t('router.collapse') : t('router.expandAll', { n: devices.length })}
              </button>
            </div>
          )}
        </>
      )}
    </div>
  );
}

export function RouterWifiStationsTable({ snapshot }: { snapshot: RouterSnapshot }) {
  const { t, formatUptime } = useI18n();
  const radios = snapshot.payload.wifi_radios ?? [];
  const stations = snapshot.payload.wifi_stations ?? [];
  const primary = radios[0];

  return (
    <div className="pg-card rounded-2xl overflow-hidden">
      <div className="px-5 py-3 border-b border-[var(--pg-border-subtle)] flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <h2 className="text-[13px] font-semibold text-[var(--pg-text)]">
            {t('router.stationsTitle')}
          </h2>
          <span className="text-xs text-[var(--pg-text-secondary)] tabular-nums">({stations.length})</span>
        </div>
        {primary && (
          <div className="text-[11px] font-mono text-[var(--pg-text-secondary)] tabular-nums">
            {primary.ssid} · Ch {primary.channel} ({primary.frequency_mhz} MHz) · {primary.htmode} · Noise {primary.noise_dbm} dBm
          </div>
        )}
      </div>

      {stations.length === 0 ? (
        <div className="p-8 text-center text-xs text-[var(--pg-text-secondary)]">
          {t('router.stationsEmpty')}
        </div>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full text-left border-collapse text-xs">
            <thead>
              <tr className="border-b border-[var(--pg-border-subtle)] text-[11px] font-medium text-[var(--pg-text-muted)] bg-[var(--pg-canvas)]/35">
                <th className="py-2.5 pl-5 pr-3 whitespace-nowrap">{t('router.col.station')}</th>
                <th className="py-2.5 px-3 whitespace-nowrap">{t('router.col.signal')}</th>
                <th className="py-2.5 px-3 whitespace-nowrap">{t('router.col.linkRate')}</th>
                <th className="py-2.5 px-3 whitespace-nowrap">{t('router.col.connected')}</th>
                <th className="py-2.5 pl-3 pr-5 text-right whitespace-nowrap">{t('router.col.staTraffic')}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--pg-border-subtle)]">
              {stations.map((s) => (
                <tr
                  key={`${s.device}-${s.mac}`}
                  className="hover:bg-[var(--pg-surface-hover)] transition-colors duration-150"
                >
                  <td className="py-2.5 pl-5 pr-3 whitespace-nowrap">
                    <div className="font-medium text-[var(--pg-text)]">{s.name || s.mac}</div>
                    {s.name && (
                      <div className="text-[11px] font-mono text-[var(--pg-text-secondary)]">{s.mac}</div>
                    )}
                  </td>
                  <td className="py-2.5 px-3 tabular-nums whitespace-nowrap">
                    <span className={`font-semibold ${signalTone(s.signal_dbm)}`}>
                      {s.signal_dbm} dBm
                    </span>
                    {s.signal_avg_dbm < 0 && s.signal_avg_dbm !== s.signal_dbm && (
                      <span className="text-[11px] text-[var(--pg-text-secondary)] ml-1.5">
                        (avg {s.signal_avg_dbm})
                      </span>
                    )}
                  </td>
                  <td className="py-2.5 px-3 tabular-nums text-[11px] font-medium whitespace-nowrap text-[var(--pg-text-secondary)]">
                    <span className="text-[var(--pg-info)]">TX {formatBitrate(s.tx_bitrate_bps)}</span>
                    <span className="text-[var(--pg-text-muted)] font-normal"> · </span>
                    <span className="text-[var(--pg-ok)]">RX {formatBitrate(s.rx_bitrate_bps)}</span>
                  </td>
                  <td className="py-2.5 px-3 tabular-nums text-[var(--pg-text-secondary)] whitespace-nowrap">
                    {formatUptime(s.connected_sec)}
                  </td>
                  <td className="py-2.5 pl-3 pr-5 text-right tabular-nums text-[11px] text-[var(--pg-text-secondary)] whitespace-nowrap">
                    ↓ {formatBytes(s.tx_bytes_total, 1)} / ↑ {formatBytes(s.rx_bytes_total, 1)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}

export function RouterConntrackHostsCard({
  snapshot,
  records = [],
}: {
  snapshot: RouterSnapshot;
  records?: RouterConntrackRecord[];
}) {
  const { t } = useI18n();
  const [expanded, setExpanded] = useState(false);
  const rawHosts = snapshot.payload.conntrack_hosts ?? [];
  const lanTotal = snapshot.payload.conntrack_lan_total ?? 0;
  const active = rawHosts.filter((h) => h.mac !== '_other' && h.entries > 0);
  if (active.length === 0 && lanTotal === 0) return null;

  const sorted = [...active].sort((a, b) => b.entries - a.entries);
  const visible = expanded ? sorted : sorted.slice(0, 5);
  const topHost = sorted[0];
  const maxEntries = Math.max(1, topHost?.entries ?? 1);

  const recordMap = new Map<string, RouterConntrackRecord>();
  for (const r of records) {
    recordMap.set(r.dev_key.toLowerCase(), r);
  }
  const holder = records.length > 0 ? records[0] : null;

  return (
    <div className="pg-card rounded-2xl overflow-hidden">
      <div className="px-5 py-3 border-b border-[var(--pg-border-subtle)] flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2 min-w-0">
          <h2 className="text-[13px] font-semibold text-[var(--pg-text)] whitespace-nowrap">
            {t('router.conntrackTitle')}
          </h2>
          <span className="text-xs text-[var(--pg-text-secondary)] tabular-nums whitespace-nowrap">
            {t('router.conntrackTotal', { n: lanTotal })}
          </span>
        </div>
        {topHost && (
          <span className="text-xs text-[var(--pg-text-secondary)] tabular-nums whitespace-nowrap">
            {t('router.conntrackTop', {
              name: topHost.name || topHost.ip || topHost.mac || '—',
              n: topHost.entries,
            })}
          </span>
        )}
      </div>

      {sorted.length === 0 ? (
        <div className="p-8 text-center text-xs text-[var(--pg-text-secondary)]">
          {t('router.conntrackEmpty')}
        </div>
      ) : (
        <div className="overflow-x-auto">
          <table className="w-full text-left border-collapse text-xs">
            <thead>
              <tr className="border-b border-[var(--pg-border-subtle)] text-[11px] font-medium text-[var(--pg-text-muted)] bg-[var(--pg-canvas)]/35">
                <th className="py-2.5 pl-5 pr-3 whitespace-nowrap">{t('router.col.host')}</th>
                <th className="py-2.5 px-3 whitespace-nowrap">{t('router.col.ipMac')}</th>
                <th className="py-2.5 px-3 whitespace-nowrap">{t('router.col.connNow')}</th>
                <th className="py-2.5 px-3 text-right whitespace-nowrap">{t('router.col.connUnreplied')}</th>
                <th className="py-2.5 pl-3 pr-5 text-right whitespace-nowrap">{t('router.col.connPeak')}</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-[var(--pg-border-subtle)]">
              {visible.map((h) => {
                const key = (h.mac || `ip:${h.ip ?? ''}`).toLowerCase();
                const rec = recordMap.get(key) ?? recordMap.get((h.ip ?? '').toLowerCase());
                const pct = Math.max(2, Math.round((h.entries / maxEntries) * 100));
                const isTop = topHost && h === topHost;
                return (
                  <tr key={key} className="hover:bg-[var(--pg-surface-hover)] transition-colors duration-150">
                    <td className="py-2.5 pl-5 pr-3 font-medium text-[var(--pg-text)] whitespace-nowrap">
                      {h.name || h.ip || h.mac || '—'}
                    </td>
                    <td className="py-2.5 px-3 font-mono text-[11px] text-[var(--pg-text-secondary)] whitespace-nowrap">
                      {h.ip || '—'}
                      {h.mac && h.mac !== h.ip ? ` · ${h.mac}` : ''}
                    </td>
                    <td className="py-2.5 px-3">
                      <span className="flex items-center gap-2.5 min-w-[150px]">
                        <span className="hidden sm:block h-1.5 w-24 rounded-full bg-[var(--pg-surface-elevated)] overflow-hidden shrink-0">
                          <span
                            className={`block h-full rounded-full ${
                              isTop ? 'bg-[var(--pg-info)]' : 'bg-[var(--pg-border-strong)]'
                            }`}
                            style={{ width: `${pct}%` }}
                          />
                        </span>
                        <span className="tabular-nums font-medium text-[var(--pg-text)] whitespace-nowrap">
                          {h.entries.toLocaleString()}
                        </span>
                      </span>
                    </td>
                    <td
                      className={`py-2.5 px-3 text-right tabular-nums whitespace-nowrap ${
                        (h.unreplied ?? 0) > 0
                          ? 'text-[var(--pg-warn)] font-medium'
                          : 'text-[var(--pg-text-muted)]'
                      }`}
                    >
                      {(h.unreplied ?? 0) > 0 ? (h.unreplied ?? 0).toLocaleString() : '—'}
                    </td>
                    <td className="py-2.5 pl-3 pr-5 text-right tabular-nums text-[var(--pg-text-secondary)] whitespace-nowrap">
                      {rec ? (
                        <span>
                          <span className="font-medium text-[var(--pg-text)]">
                            {rec.peak_entries.toLocaleString()}
                          </span>
                          <span className="text-[11px] text-[var(--pg-text-muted)]">
                            {' · '}
                            {formatClock(rec.peak_ts, true)}
                          </span>
                        </span>
                      ) : (
                        '—'
                      )}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}

      {sorted.length > 5 && (
        <div className="py-2.5 border-t border-[var(--pg-border-subtle)] flex justify-center">
          <button
            type="button"
            onClick={() => setExpanded((v) => !v)}
            className="px-3.5 py-1 rounded-full border border-[var(--pg-border-strong)] bg-[var(--pg-surface-elevated)] text-[11px] font-medium text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] transition-colors duration-150"
          >
            {expanded ? t('router.collapse') : t('router.expandAll', { n: sorted.length })}
          </button>
        </div>
      )}

      {holder && (
        <div className="px-5 py-2.5 border-t border-[var(--pg-border-subtle)] text-[11px] text-[var(--pg-text-secondary)] tabular-nums">
          {t('router.conntrackHolder', {
            name: holder.name || holder.ip || holder.mac || '—',
            n: holder.peak_entries.toLocaleString(),
            time: formatClock(holder.peak_ts, true),
          })}
        </div>
      )}
    </div>
  );
}
