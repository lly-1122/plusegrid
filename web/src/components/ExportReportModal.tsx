import { useEffect, useMemo, useState } from 'react';
import { ChevronDown, Download, ExternalLink, FileSpreadsheet, FileText, Info } from 'lucide-react';
import { api, formatBytes, formatBytesRate, formatDurationSec } from '../api/client';
import { useI18n } from '../i18n';
import type {
  HostOverview,
  ReportCSVMode,
  ReportFormat,
  ReportPreset,
  ReportPreviewData,
  ReportScope,
} from '../types/monitor';
import { Button, DropdownMenu, Modal, Segmented } from './ui';

interface ExportReportModalProps {
  hosts: HostOverview[];
  defaultScope?: ReportScope;
  onClose: () => void;
}

function toDateInputValue(d: Date): string {
  const yyyy = d.getFullYear();
  const mm = String(d.getMonth() + 1).padStart(2, '0');
  const dd = String(d.getDate()).padStart(2, '0');
  return `${yyyy}-${mm}-${dd}`;
}

export function ExportReportModal({
  hosts,
  defaultScope = 'all',
  onClose,
}: ExportReportModalProps) {
  const { t, locale } = useI18n();
  const [preset, setPreset] = useState<ReportPreset>('30d');
  const [startDate, setStartDate] = useState<string>(() => {
    const d = new Date();
    d.setDate(d.getDate() - 30);
    return toDateInputValue(d);
  });
  const [endDate, setEndDate] = useState<string>(() => toDateInputValue(new Date()));
  const [scope, setScope] = useState<ReportScope>(defaultScope);
  const [selectedHostIds, setSelectedHostIds] = useState<string[]>(() => hosts.map((h) => h.id));
  const [reportLang, setReportLang] = useState<'zh-CN' | 'en-US'>(locale);

  const [preview, setPreview] = useState<ReportPreviewData | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState('');

  const customBounds = useMemo(() => {
    if (preset !== 'custom') return { from: undefined, to: undefined };
    const fromDate = new Date(`${startDate}T00:00:00`);
    const toDate = new Date(`${endDate}T23:59:59`);
    if (Number.isNaN(fromDate.getTime()) || Number.isNaN(toDate.getTime())) {
      return { from: undefined, to: undefined };
    }
    return {
      from: Math.floor(fromDate.getTime() / 1000),
      to: Math.floor(toDate.getTime() / 1000),
    };
  }, [preset, startDate, endDate]);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError('');
    api
      .getReportPreview({
        preset,
        from: customBounds.from,
        to: customBounds.to,
        scope,
        hostIds: scope === 'custom' ? selectedHostIds : undefined,
        lang: reportLang,
      })
      .then((res) => {
        if (!cancelled) setPreview(res);
      })
      .catch((err) => {
        if (!cancelled) setError(err instanceof Error ? err.message : 'Failed to load preview');
      })
      .finally(() => {
        if (!cancelled) setLoading(false);
      });
    return () => {
      cancelled = true;
    };
  }, [preset, customBounds.from, customBounds.to, scope, selectedHostIds, reportLang]);

  const toggleHostId = (id: string) => {
    setSelectedHostIds((prev) =>
      prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id],
    );
  };

  const triggerExport = (format: ReportFormat, csvMode?: ReportCSVMode, inline = false) => {
    const url = api.buildReportExportURL({
      preset,
      from: customBounds.from,
      to: customBounds.to,
      scope,
      hostIds: scope === 'custom' ? selectedHostIds : undefined,
      lang: reportLang,
      format,
      csvMode,
      inline,
    });
    if (inline) {
      window.open(url, '_blank', 'noopener,noreferrer');
      return;
    }
    const a = document.createElement('a');
    a.href = url;
    a.download = '';
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
  };

  const roleText = (role: string) => {
    if (role === 'gateway') return t('router.role.gateway');
    if (role === 'ap') return t('router.role.ap');
    if (role === 'generic') return t('router.role.generic');
    return t('entity.host');
  };

  const customDisabled = scope === 'custom' && selectedHostIds.length === 0;

  return (
    <Modal
      maxWidthClass="max-w-3xl"
      onClose={onClose}
      icon={
        <div className="w-8 h-8 rounded-[6px] bg-[var(--pg-accent-soft)] border border-[var(--pg-accent-border)] text-[var(--pg-accent)] flex items-center justify-center">
          <FileText className="w-4 h-4" />
        </div>
      }
      title={t('report.title')}
      subtitle={t('report.subtitle')}
      footerLeft={
        <Button variant="ghost" size="md" onClick={onClose}>
          {t('common.cancel')}
        </Button>
      }
      footerRight={
        <>
          <Button
            variant="secondary"
            size="md"
            disabled={customDisabled}
            icon={<ExternalLink className="w-3.5 h-3.5" />}
            onClick={() => triggerExport('html', undefined, true)}
          >
            {t('report.openHtml')}
          </Button>

          {/* Split primary button: HTML default + secondary formats dropdown */}
          <div className="inline-flex items-center">
            <Button
              variant="primary"
              size="md"
              disabled={customDisabled}
              icon={<Download className="w-3.5 h-3.5" />}
              onClick={() => triggerExport('html')}
              className="rounded-r-none"
            >
              {t('report.downloadHtml')}
            </Button>
            <DropdownMenu
              direction="up"
              align="right"
              widthClass="min-w-[188px]"
              items={[
                {
                  id: 'md',
                  label: t('report.downloadMd'),
                  icon: <FileText className="w-3.5 h-3.5" />,
                  disabled: customDisabled,
                  onClick: () => triggerExport('md'),
                },
                {
                  id: 'csv-summary',
                  label: t('report.downloadCsvSummary'),
                  icon: <FileSpreadsheet className="w-3.5 h-3.5" />,
                  disabled: customDisabled,
                  onClick: () => triggerExport('csv', 'summary'),
                },
                {
                  id: 'csv-daily',
                  label: t('report.downloadCsvDaily'),
                  icon: <FileSpreadsheet className="w-3.5 h-3.5" />,
                  disabled: customDisabled,
                  onClick: () => triggerExport('csv', 'daily'),
                },
              ]}
              trigger={({ open, toggle }) => (
                <button
                  type="button"
                  disabled={customDisabled}
                  onClick={toggle}
                  aria-label={t('report.moreFormats')}
                  title={t('report.moreFormats')}
                  aria-expanded={open}
                  aria-haspopup="menu"
                  className="pg-btn-primary h-8 w-8 rounded-l-none rounded-r-[6px] border-l border-[var(--pg-accent-fg)]/20 inline-flex items-center justify-center disabled:opacity-45 transition-colors duration-150 outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)]"
                >
                  <ChevronDown className={`w-3.5 h-3.5 transition-transform duration-150 ${open ? 'rotate-180' : ''}`} />
                </button>
              )}
            />
          </div>
        </>
      }
    >
      <div className="p-5 space-y-4">
        {/* Symmetric uniform 32px filter controls */}
        <div className="space-y-3">
          <div className="grid grid-cols-1 md:grid-cols-12 gap-3">
            <div className="md:col-span-8">
              <label className="block text-[11px] font-medium text-[var(--pg-text-muted)] mb-1.5">
                {t('report.range')}
              </label>
              <Segmented
                fullWidth
                size="md"
                value={preset}
                onChange={setPreset}
                options={[
                  { value: '30d', label: t('report.preset.30d') },
                  { value: '7d', label: t('report.preset.7d') },
                  { value: 'last_month', label: t('report.preset.last_month') },
                  { value: 'custom', label: t('report.preset.custom') },
                ]}
              />
            </div>

            <div className="md:col-span-4">
              <label className="block text-[11px] font-medium text-[var(--pg-text-muted)] mb-1.5">
                {t('report.language')}
              </label>
              <Segmented
                fullWidth
                size="md"
                value={reportLang}
                onChange={setReportLang}
                options={[
                  { value: 'zh-CN', label: '中文' },
                  { value: 'en-US', label: 'English' },
                ]}
              />
            </div>
          </div>

          <div>
            <label className="block text-[11px] font-medium text-[var(--pg-text-muted)] mb-1.5">
              {t('report.scope')}
            </label>
            <Segmented
              fullWidth
              size="md"
              value={scope}
              onChange={setScope}
              options={[
                { value: 'all', label: t('report.scope.all') },
                { value: 'hosts', label: t('report.scope.hosts') },
                { value: 'network', label: t('report.scope.network') },
                { value: 'custom', label: t('report.scope.custom') },
              ]}
            />
          </div>
        </div>

        {/* Custom Date Inputs */}
        {preset === 'custom' && (
          <div className="grid grid-cols-2 gap-3 rounded-xl border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/40 p-3">
            <div>
              <label className="block text-[11px] text-[var(--pg-text-muted)] mb-1">
                {t('report.startDate')}
              </label>
              <input
                type="date"
                value={startDate}
                onChange={(e) => setStartDate(e.target.value)}
                className="pg-input w-full h-8 rounded-[6px] px-2.5 text-xs font-mono"
              />
            </div>
            <div>
              <label className="block text-[11px] text-[var(--pg-text-muted)] mb-1">
                {t('report.endDate')}
              </label>
              <input
                type="date"
                value={endDate}
                onChange={(e) => setEndDate(e.target.value)}
                className="pg-input w-full h-8 rounded-[6px] px-2.5 text-xs font-mono"
              />
            </div>
          </div>
        )}

        {/* Custom Node Picker */}
        {scope === 'custom' && (
          <div className="rounded-xl border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/40 p-3">
            <div className="flex flex-wrap gap-2">
              {hosts.map((h) => {
                const checked = selectedHostIds.includes(h.id);
                return (
                  <button
                    key={h.id}
                    type="button"
                    onClick={() => toggleHostId(h.id)}
                    className={`h-7 px-2.5 rounded-[6px] border text-xs font-medium transition-colors duration-150 ${
                      checked
                        ? 'border-[var(--pg-accent-border)] bg-[var(--pg-accent-soft)] text-[var(--pg-accent)]'
                        : 'border-[var(--pg-border-subtle)] bg-[var(--pg-surface)] text-[var(--pg-text-muted)] hover:text-[var(--pg-text)]'
                    }`}
                  >
                    {h.name}
                  </button>
                );
              })}
            </div>
          </div>
        )}

        {error && (
          <div className="rounded-[6px] bg-[var(--pg-danger-soft)] border border-[var(--pg-danger-border)] px-3.5 py-2 text-xs text-[var(--pg-danger)]">
            {error}
          </div>
        )}

        {/* Live Executive Preview */}
        {loading && !preview ? (
          <div className="py-10 text-center text-xs text-[var(--pg-text-muted)]">
            {t('report.previewLoading')}
          </div>
        ) : preview ? (
          <div className={`space-y-3.5 transition-opacity ${loading ? 'opacity-60' : ''}`}>
            <div className="grid grid-cols-2 sm:grid-cols-4 gap-2.5">
              <div className="rounded-xl border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/40 p-3">
                <div className="text-[11px] text-[var(--pg-text-muted)]">{t('report.kpi.sla')}</div>
                <div className="text-base font-semibold tabular-nums mt-0.5 text-[var(--pg-ok)]">
                  {preview.summary.overall_sla_pct.toFixed(2)}%
                </div>
                <div className="text-[11px] text-[var(--pg-text-muted)] tabular-nums">
                  {preview.summary.online_nodes_now}/{preview.summary.total_nodes} {t('status.online')}
                </div>
              </div>
              <div className="rounded-xl border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/40 p-3">
                <div className="text-[11px] text-[var(--pg-text-muted)] truncate">
                  {preview.summary.traffic_basis === 'gateway'
                    ? t('report.kpi.trafficGateway')
                    : t('report.kpi.trafficSelected')}
                </div>
                <div className="text-base font-semibold tabular-nums mt-0.5 text-[var(--pg-text)]">
                  {formatBytes(preview.summary.total_traffic_bytes, 2)}
                </div>
                <div className="text-[11px] font-medium tabular-nums truncate">
                  <span className="text-[var(--pg-ok)]">↓ {formatBytes(preview.summary.total_rx_bytes, 1)}</span>
                  <span className="text-[var(--pg-text-muted)] font-normal"> · </span>
                  <span className="text-[var(--pg-info)]">↑ {formatBytes(preview.summary.total_tx_bytes, 1)}</span>
                </div>
              </div>
              <div className="rounded-xl border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/40 p-3">
                <div className="text-[11px] text-[var(--pg-text-muted)]">{t('report.kpi.coverage')}</div>
                <div className="text-base font-semibold tabular-nums mt-0.5 text-[var(--pg-text)]">
                  {preview.summary.avg_data_coverage_pct.toFixed(1)}%
                </div>
                <div className="text-[11px] text-[var(--pg-text-muted)] tabular-nums">
                  {preview.summary.host_nodes}H · {preview.summary.network_nodes}N
                </div>
              </div>
              <div className="rounded-xl border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/40 p-3">
                <div className="text-[11px] text-[var(--pg-text-muted)]">{t('report.kpi.incidents')}</div>
                <div className="text-base font-semibold tabular-nums mt-0.5 text-[var(--pg-text)]">
                  {preview.summary.incidents_total}
                </div>
                <div className="text-[11px] text-[var(--pg-text-muted)] tabular-nums">
                  MTTR {preview.summary.avg_mttr_sec > 0 ? formatDurationSec(preview.summary.avg_mttr_sec) : '—'}
                </div>
              </div>
            </div>

            {preview.summary.has_partial_coverage && (
              <div className="flex items-start gap-2 rounded-xl border border-[var(--pg-warn-border)] bg-[var(--pg-warn-soft)] px-3 py-2 text-[11px] text-[var(--pg-warn)]">
                <Info className="w-3.5 h-3.5 shrink-0 mt-0.5" />
                <span>{t('report.partialCoverageNote')}</span>
              </div>
            )}

            {/* Compact Per-Node Preview Table */}
            <div className="rounded-xl border border-[var(--pg-border-subtle)] overflow-hidden">
              <div className="px-3.5 py-2 border-b border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/50 text-[11px] font-semibold uppercase tracking-wide text-[var(--pg-text-secondary)]">
                {t('report.previewNodes')} ({preview.nodes.length})
              </div>
              {preview.nodes.length === 0 ? (
                <div className="p-5 text-center text-xs text-[var(--pg-text-muted)]">
                  {t('report.noNodes')}
                </div>
              ) : (
                <div className="overflow-x-auto max-h-52 overflow-y-auto">
                  <table className="w-full text-left border-collapse text-xs tabular-nums">
                    <thead>
                      <tr className="border-b border-[var(--pg-border-subtle)] text-[10px] uppercase tracking-wider text-[var(--pg-text-muted)] bg-[var(--pg-surface-elevated)]/30">
                        <th className="py-2 pl-3.5 pr-2 whitespace-nowrap">{t('report.col.node')}</th>
                        <th className="py-2 px-2 text-right whitespace-nowrap">{t('report.col.coverage')}</th>
                        <th className="py-2 px-2 text-right whitespace-nowrap">{t('report.col.traffic')}</th>
                        <th className="py-2 px-2 text-right whitespace-nowrap">{t('report.col.peakBw')}</th>
                        <th className="py-2 pl-2 pr-3.5 text-right whitespace-nowrap">{t('report.col.cpuMem')}</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-[var(--pg-border-subtle)]">
                      {preview.nodes.map((n) => (
                        <tr key={n.host_id}>
                          <td className="py-2 pl-3.5 pr-2 whitespace-nowrap">
                            <span className="font-medium text-[var(--pg-text)]">{n.name}</span>
                            <span className="ml-1.5 text-[10px] px-1.5 py-0.5 rounded bg-[var(--pg-surface-elevated)] text-[var(--pg-text-muted)]">
                              {roleText(n.role)}
                            </span>
                          </td>
                          <td className="py-2 px-2 text-right text-[var(--pg-text-secondary)] whitespace-nowrap">
                            {n.data_coverage_pct.toFixed(1)}%
                          </td>
                          <td className="py-2 px-2 text-right whitespace-nowrap">
                            <div className="font-medium text-[var(--pg-text)]">{formatBytes(n.total_bytes, 2)}</div>
                            <div className="text-[10px] font-medium">
                              <span className="text-[var(--pg-ok)]">↓{formatBytes(n.rx_bytes, 1)}</span>
                              <span className="text-[var(--pg-text-muted)] font-normal"> / </span>
                              <span className="text-[var(--pg-info)]">↑{formatBytes(n.tx_bytes, 1)}</span>
                            </div>
                          </td>
                          <td className="py-2 px-2 text-right text-[11px] text-[var(--pg-text-secondary)] whitespace-nowrap">
                            {formatBytesRate(n.p95_total_bps)} / {formatBytesRate(n.peak_total_bps)}
                          </td>
                          <td className="py-2 pl-2 pr-3.5 text-right text-[11px] text-[var(--pg-text-secondary)] whitespace-nowrap">
                            {n.cpu_p95.toFixed(1)}% / {n.mem_p95.toFixed(1)}%
                            {n.is_network && n.min_mem_avail_bytes ? (
                              <div className="text-[10px] text-[var(--pg-text-muted)]">
                                min {formatBytes(n.min_mem_avail_bytes, 1)}
                              </div>
                            ) : null}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              )}
            </div>
          </div>
        ) : null}
      </div>
    </Modal>
  );
}
