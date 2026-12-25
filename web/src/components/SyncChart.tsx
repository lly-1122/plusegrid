import React, { createContext, useContext, useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { formatClock } from '../api/client';
import { useI18n } from '../i18n';

interface ChartSyncState {
  hoverTs: number | null;
  setHoverTs: (ts: number | null) => void;
  brushStartTs: number | null;
  brushEndTs: number | null;
  setBrush: (start: number | null, end: number | null) => void;
}

const ChartSyncContext = createContext<ChartSyncState | null>(null);

export function ChartSyncProvider({ children }: { children: React.ReactNode }) {
  const [hoverTs, setHoverTs] = useState<number | null>(null);
  const [brushStartTs, setBrushStartTs] = useState<number | null>(null);
  const [brushEndTs, setBrushEndTs] = useState<number | null>(null);

  const value = useMemo<ChartSyncState>(
    () => ({
      hoverTs,
      setHoverTs,
      brushStartTs,
      brushEndTs,
      setBrush: (start, end) => {
        setBrushStartTs(start);
        setBrushEndTs(end);
      },
    }),
    [hoverTs, brushStartTs, brushEndTs],
  );

  return <ChartSyncContext.Provider value={value}>{children}</ChartSyncContext.Provider>;
}

export interface ChartSeriesDef {
  key: string;
  label: string;
  color: string;
  fill?: boolean;
  dashed?: boolean;
  values: { ts: number; v: number }[];
}

interface SyncChartProps {
  title: string;
  subtitle?: string;
  headerRight?: React.ReactNode;
  series: ChartSeriesDef[];
  height?: number;
  fixedMax?: number;
  minMax?: number;
  formatValue: (v: number) => string;
  onBrushRange?: (fromTs: number, toTs: number) => void;
  includeDate?: boolean;
}

function niceUpperBound(maxVal: number, fixedMax?: number, minMax = 1): number {
  if (fixedMax !== undefined) return fixedMax;
  const target = Math.max(maxVal * 1.15, minMax);
  const exp = Math.pow(10, Math.floor(Math.log10(target)));
  const frac = target / exp;
  let niceFrac = 1;
  if (frac <= 1) niceFrac = 1;
  else if (frac <= 2) niceFrac = 2;
  else if (frac <= 2.5) niceFrac = 2.5;
  else if (frac <= 5) niceFrac = 5;
  else niceFrac = 10;
  return niceFrac * exp;
}

function findNearestIndex(points: { ts: number; v: number }[], targetTs: number): number {
  if (points.length === 0) return -1;
  let lo = 0;
  let hi = points.length - 1;
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if (points[mid].ts < targetTs) lo = mid + 1;
    else hi = mid;
  }
  if (lo > 0 && Math.abs(points[lo - 1].ts - targetTs) < Math.abs(points[lo].ts - targetTs)) {
    return lo - 1;
  }
  return lo;
}

/**
 * Span-aware smart X-axis timestamp formatter:
 * - <= 30m (15m preset): HH:mm:ss
 * - 30m .. 36h (1h / 6h / 24h): HH:mm (clean, no noisy seconds; shows MM-DD HH:mm on first tick if multi-day on wide screen)
 * - > 36h (7d / 30d): MM-DD on compact widths, MM-DD HH:mm on wide widths
 */
function formatSmartAxisTime(tsSec: number, spanSec: number, compactWidth: boolean, crossesDate: boolean, isFirstTick: boolean): string {
  const d = new Date(tsSec * 1000);
  const mo = String(d.getMonth() + 1).padStart(2, '0');
  const da = String(d.getDate()).padStart(2, '0');
  const hh = String(d.getHours()).padStart(2, '0');
  const mm = String(d.getMinutes()).padStart(2, '0');
  const ss = String(d.getSeconds()).padStart(2, '0');

  if (spanSec <= 1800) {
    return `${hh}:${mm}:${ss}`;
  }
  if (spanSec <= 129600) {
    if (crossesDate && !compactWidth && isFirstTick) {
      return `${mo}-${da} ${hh}:${mm}`;
    }
    return `${hh}:${mm}`;
  }
  return compactWidth ? `${mo}-${da}` : `${mo}-${da} ${hh}:${mm}`;
}

export function SyncChart({
  title,
  subtitle,
  headerRight,
  series,
  height = 172,
  fixedMax,
  minMax = 1,
  formatValue,
  onBrushRange,
  includeDate = false,
}: SyncChartProps) {
  const { t } = useI18n();
  const sync = useContext(ChartSyncContext);
  const gradPrefix = useId().replace(/:/g, '');
  const containerRef = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(320);
  const [localHoverTs, setLocalHoverTs] = useState<number | null>(null);
  const [fullScale, setFullScale] = useState(false);
  const dragOriginRef = useRef<number | null>(null);

  useLayoutEffect(() => {
    const el = containerRef.current;
    if (!el) return;
    const measure = () => {
      const w = Math.floor(el.getBoundingClientRect().width);
      if (w > 80) setWidth((prev) => (prev === w ? prev : w));
    };
    measure();
    const ro = new ResizeObserver((entries) => {
      const w = Math.floor(entries[0]?.contentRect.width ?? 0);
      if (w > 80) setWidth((prev) => (prev === w ? prev : w));
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const primary = series[0]?.values ?? [];
  const { minTs, maxTs, rawMax, smartYMax, fullYMax, hasOutlierSpike } = useMemo(() => {
    let lo = Infinity;
    let hi = -Infinity;
    let maxV = 0;
    const allVals: number[] = [];

    for (const s of series) {
      for (const p of s.values) {
        if (p.ts < lo) lo = p.ts;
        if (p.ts > hi) hi = p.ts;
        if (Number.isFinite(p.v) && p.v >= 0) {
          if (p.v > maxV) maxV = p.v;
          allVals.push(p.v);
        }
      }
    }

    const fallbackMax = niceUpperBound(0, fixedMax, minMax);
    if (!Number.isFinite(lo) || !Number.isFinite(hi)) {
      return {
        minTs: 0,
        maxTs: 1,
        rawMax: 0,
        smartYMax: fallbackMax,
        fullYMax: fallbackMax,
        hasOutlierSpike: false,
      };
    }
    if (lo === hi) {
      lo -= 30;
      hi += 30;
    }

    const computedFullMax = niceUpperBound(maxV, fixedMax, minMax);
    if (fixedMax !== undefined || allVals.length < 10 || maxV <= 0) {
      return {
        minTs: lo,
        maxTs: hi,
        rawMax: maxV,
        smartYMax: computedFullMax,
        fullYMax: computedFullMax,
        hasOutlierSpike: false,
      };
    }

    allVals.sort((a, b) => a - b);
    const p95Idx = Math.min(allVals.length - 1, Math.floor(allVals.length * 0.95));
    const p95 = allVals[p95Idx];

    if (p95 > 0 && maxV > Math.max(minMax * 2.2, p95 * 2.6)) {
      const clampedBound = niceUpperBound(p95 * 1.28, undefined, minMax);
      if (clampedBound < computedFullMax * 0.72 && clampedBound < maxV * 0.85) {
        return {
          minTs: lo,
          maxTs: hi,
          rawMax: maxV,
          smartYMax: clampedBound,
          fullYMax: computedFullMax,
          hasOutlierSpike: true,
        };
      }
    }

    return {
      minTs: lo,
      maxTs: hi,
      rawMax: maxV,
      smartYMax: computedFullMax,
      fullYMax: computedFullMax,
      hasOutlierSpike: false,
    };
  }, [series, fixedMax, minMax]);

  const yMax = hasOutlierSpike && !fullScale ? smartYMax : fullYMax;

  // Fixed width per series readout (in "ch") so hover values never reflow the header.
  const valueWidths = useMemo(() => {
    return series.map((s) => {
      let maxLen = 1;
      const consider = (v: number) => {
        const len = formatValue(v).length;
        if (len > maxLen) maxLen = len;
      };
      consider(0);
      consider(rawMax);
      const n = s.values.length;
      if (n > 0) {
        consider(s.values[n - 1].v);
        const step = Math.max(1, Math.floor(n / 64));
        for (let i = 0; i < n; i += step) consider(s.values[i].v);
      }
      return maxLen;
    });
  }, [series, rawMax, formatValue]);

  const yTicks = [0, 0.25, 0.5, 0.75, 1].map((r) => yMax * r);
  const maxYLabelLen = Math.max(4, ...yTicks.map((tv) => formatValue(tv).length));
  const padLeft = Math.min(92, Math.max(54, Math.ceil(maxYLabelLen * 6.8 + 14)));
  const pad = { top: 10, right: 14, bottom: 24, left: padLeft };
  const plotW = Math.max(40, width - pad.left - pad.right);
  const plotH = Math.max(40, height - pad.top - pad.bottom);

  const xOf = (ts: number) => pad.left + ((ts - minTs) / Math.max(1, maxTs - minTs)) * plotW;
  const yOf = (v: number) => pad.top + plotH - (Math.max(0, Math.min(yMax, v)) / Math.max(1e-9, yMax)) * plotH;
  const tsOfX = (px: number) => {
    const ratio = Math.max(0, Math.min(1, (px - pad.left) / plotW));
    return Math.round(minTs + ratio * (maxTs - minTs));
  };

  const activeHoverTs = sync ? sync.hoverTs : localHoverTs;
  const setHover = (ts: number | null) => {
    if (sync) sync.setHoverTs(ts);
    else setLocalHoverTs(ts);
  };

  const activeIndices = useMemo(() => {
    if (activeHoverTs === null || primary.length === 0) return null;
    return series.map((s) => {
      const idx = findNearestIndex(s.values, activeHoverTs);
      return idx >= 0 ? s.values[idx] : null;
    });
  }, [activeHoverTs, series, primary.length]);

  const spanSec = Math.max(1, maxTs - minTs);
  const compactWidth = width < 440;
  const crossesDate = useMemo(() => {
    if (minTs <= 0 || maxTs <= 0) return false;
    const d1 = new Date(minTs * 1000);
    const d2 = new Date(maxTs * 1000);
    return d1.getDate() !== d2.getDate() || d1.getMonth() !== d2.getMonth();
  }, [minTs, maxTs]);

  const xTickCount = width < 380 ? 3 : width < 520 ? 4 : 5;
  const xTicks = Array.from({ length: xTickCount }, (_, i) =>
    Math.round(minTs + (i / (xTickCount - 1)) * (maxTs - minTs)),
  );

  // Outlier peak triangles along top edge when clamped
  const clampedMarkers = useMemo(() => {
    if (!hasOutlierSpike || fullScale) return [];
    const markers: { x: number; color: string; val: number }[] = [];
    for (const s of series) {
      let lastMarkerX = -999;
      for (const p of s.values) {
        if (p.v > yMax) {
          const px = padLeft + ((p.ts - minTs) / Math.max(1, maxTs - minTs)) * plotW;
          if (Math.abs(px - lastMarkerX) >= 9) {
            markers.push({ x: px, color: s.color, val: p.v });
            lastMarkerX = px;
          }
        }
      }
    }
    return markers;
  }, [hasOutlierSpike, fullScale, series, yMax, padLeft, minTs, maxTs, plotW]);

  const handleMouseMove = (e: React.MouseEvent<SVGSVGElement>) => {
    if (primary.length === 0) return;
    const rect = e.currentTarget.getBoundingClientRect();
    const x = e.clientX - rect.left;
    const ts = tsOfX(x);
    setHover(ts);
    if (dragOriginRef.current !== null && sync) {
      sync.setBrush(dragOriginRef.current, ts);
    }
  };

  const handleMouseDown = (e: React.MouseEvent<SVGSVGElement>) => {
    if (e.button !== 0 || primary.length < 2 || !onBrushRange) return;
    const rect = e.currentTarget.getBoundingClientRect();
    const ts = tsOfX(e.clientX - rect.left);
    dragOriginRef.current = ts;
    sync?.setBrush(ts, ts);
  };

  const handleMouseUp = () => {
    if (dragOriginRef.current === null) return;
    const start = sync?.brushStartTs ?? dragOriginRef.current;
    const end = sync?.brushEndTs ?? start;
    dragOriginRef.current = null;
    sync?.setBrush(null, null);
    if (start !== null && end !== null && onBrushRange) {
      const lo = Math.min(start, end);
      const hi = Math.max(start, end);
      if (hi - lo >= 15) {
        onBrushRange(lo, hi);
      }
    }
  };

  const handleMouseLeave = () => {
    setHover(null);
    if (dragOriginRef.current !== null) {
      dragOriginRef.current = null;
      sync?.setBrush(null, null);
    }
  };

  // Mobile & Tablet touch scrubbing (pan-y preserves native vertical page scroll)
  const handleTouchScrub = (e: React.TouchEvent<SVGSVGElement>) => {
    if (primary.length === 0 || e.touches.length === 0) return;
    const touch = e.touches[0];
    const rect = e.currentTarget.getBoundingClientRect();
    setHover(tsOfX(touch.clientX - rect.left));
  };

  const handleTouchEnd = () => {
    setHover(null);
  };

  const brushX1 =
    sync?.brushStartTs != null && sync?.brushEndTs != null
      ? Math.max(pad.left, Math.min(pad.left + plotW, xOf(Math.min(sync.brushStartTs, sync.brushEndTs))))
      : null;
  const brushX2 =
    sync?.brushStartTs != null && sync?.brushEndTs != null
      ? Math.max(pad.left, Math.min(pad.left + plotW, xOf(Math.max(sync.brushStartTs, sync.brushEndTs))))
      : null;

  const hoverPointTs = activeIndices?.[0]?.ts ?? null;
  const hoverX = hoverPointTs !== null ? xOf(hoverPointTs) : null;
  const showHoverDate = includeDate || spanSec > 43200;

  const timeChip =
    primary.length > 0 ? (
      <span className="text-[11px] px-1.5 py-0.5 rounded bg-[var(--pg-surface-elevated)] text-[var(--pg-text-secondary)] whitespace-nowrap tabular-nums shrink-0">
        {formatClock(hoverPointTs ?? primary[primary.length - 1].ts, showHoverDate)}
      </span>
    ) : null;

  const legendNodes = (
    <>
      {series.map((s, idx) => {
        const pt = activeIndices ? activeIndices[idx] : s.values[s.values.length - 1];
        return (
          <div key={s.key} className="flex items-center gap-1.5 shrink-0">
            <span
              className="inline-block w-2 h-2 rounded-full shrink-0"
              style={{ backgroundColor: s.color }}
            />
            <span className="text-[var(--pg-text-secondary)] whitespace-nowrap">{s.label}</span>
            <span
              className="inline-block font-medium text-[var(--pg-text)] whitespace-nowrap text-right"
              style={{ minWidth: `${valueWidths[idx] ?? 4}ch` }}
            >
              {pt ? formatValue(pt.v) : '—'}
            </span>
          </div>
        );
      })}
      {hasOutlierSpike && (
        <button
          type="button"
          onClick={() => setFullScale((v) => !v)}
          className={`pg-tactile-subtle h-6 px-2 rounded-[6px] border text-[11px] font-mono whitespace-nowrap inline-flex items-center gap-1 shrink-0 ${
            fullScale
              ? 'border-[var(--pg-accent-border)] bg-[var(--pg-accent-soft)] text-[var(--pg-accent)]'
              : 'border-[var(--pg-warn-border)] bg-[var(--pg-warn-soft)] text-[var(--pg-warn)]'
          }`}
        >
          <span>▲</span>
          <span>
            {fullScale
              ? t('chart.smartScale')
              : t('chart.spikeClamped', { max: formatValue(rawMax) })}
          </span>
        </button>
      )}
      {headerRight}
    </>
  );

  // Narrow cards (e.g. the 3-up container mini charts): deterministic two-row header instead of
  // auto-wrapping — title (ellipsised) + time on row 1, single non-wrapping legend row below.
  const compactHeader = width < 420;

  return (
    <div className="pg-card rounded-2xl p-3.5 sm:p-4 select-none min-w-0 overflow-hidden">
      {compactHeader ? (
        <div className="mb-2.5 min-w-0">
          <div className="flex items-center justify-between gap-2 min-w-0">
            <h3 className="text-[13px] font-semibold text-[var(--pg-text)] truncate min-w-0">{title}</h3>
            {subtitle && (
              <span className="text-[11px] text-[var(--pg-text-secondary)] truncate tabular-nums shrink-0 max-w-[45%]">
                {subtitle}
              </span>
            )}
            {timeChip}
          </div>
          <div className="mt-1.5 flex items-center gap-2.5 text-xs tabular-nums whitespace-nowrap overflow-hidden">
            {legendNodes}
          </div>
        </div>
      ) : (
        <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1.5 mb-2.5">
          <div className="flex items-baseline gap-2 min-w-0">
            <h3 className="text-[13px] font-semibold text-[var(--pg-text)] whitespace-nowrap">{title}</h3>
            {subtitle && (
              <span className="text-[11px] text-[var(--pg-text-secondary)] truncate tabular-nums">{subtitle}</span>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-x-2.5 sm:gap-x-3 gap-y-1 text-xs tabular-nums whitespace-nowrap">
            {legendNodes}
            {timeChip}
          </div>
        </div>
      )}

      <div ref={containerRef} className="w-full min-w-0 overflow-hidden">
        {primary.length === 0 ? (
          <div
            style={{ height }}
            className="flex items-center justify-center text-xs text-[var(--pg-text-secondary)] rounded-2xl border border-dashed border-[var(--pg-border)]"
          >
            {t('chart.waiting')}
          </div>
        ) : (
          <svg
            width={width}
            height={height}
            viewBox={`0 0 ${width} ${height}`}
            style={{ touchAction: 'pan-y' }}
            className={onBrushRange ? 'cursor-crosshair block w-full max-w-full' : 'block w-full max-w-full'}
            onMouseMove={handleMouseMove}
            onMouseDown={handleMouseDown}
            onMouseUp={handleMouseUp}
            onMouseLeave={handleMouseLeave}
            onTouchStart={handleTouchScrub}
            onTouchMove={handleTouchScrub}
            onTouchEnd={handleTouchEnd}
            onTouchCancel={handleTouchEnd}
          >
            <defs>
              {series.map((s) =>
                s.fill ? (
                  <linearGradient
                    key={s.key}
                    id={`${gradPrefix}-${s.key}`}
                    x1="0"
                    y1="0"
                    x2="0"
                    y2="1"
                  >
                    <stop offset="0%" stopColor={s.color} stopOpacity="0.24" />
                    <stop offset="100%" stopColor={s.color} stopOpacity="0.01" />
                  </linearGradient>
                ) : null,
              )}
            </defs>

            {/* Horizontal grid lines & Y labels */}
            {yTicks.map((tv, i) => {
              const y = yOf(tv);
              return (
                <g key={i}>
                  <line
                    x1={pad.left}
                    x2={pad.left + plotW}
                    y1={y}
                    y2={y}
                    stroke="var(--pg-grid-line)"
                    strokeWidth={1}
                    strokeDasharray={i === 0 ? undefined : '3 3'}
                  />
                  <text
                    x={pad.left - 8}
                    y={y + 3.5}
                    textAnchor="end"
                    fontSize={11}
                    fill="var(--pg-text-secondary)"
                    className="tabular-nums"
                  >
                    {formatValue(tv)}
                  </text>
                </g>
              );
            })}

            {/* Smart span-aware X axis labels */}
            {xTicks.map((ts, i) => (
              <text
                key={i}
                x={xOf(ts)}
                y={height - 6}
                textAnchor={i === 0 ? 'start' : i === xTicks.length - 1 ? 'end' : 'middle'}
                fontSize={11}
                fill="var(--pg-text-secondary)"
                className="tabular-nums"
              >
                {formatSmartAxisTime(ts, spanSec, compactWidth, crossesDate, i === 0)}
              </text>
            ))}

            {/* Brush selection overlay */}
            {brushX1 !== null && brushX2 !== null && brushX2 - brushX1 > 2 && (
              <rect
                x={brushX1}
                y={pad.top}
                width={brushX2 - brushX1}
                height={plotH}
                fill="var(--pg-accent)"
                fillOpacity={0.14}
                stroke="var(--pg-accent)"
                strokeOpacity={0.55}
                strokeWidth={1}
              />
            )}

            {/* Series areas & lines */}
            {series.map((s) => {
              if (s.values.length === 0) return null;
              const linePts = s.values.map((p) => `${xOf(p.ts).toFixed(1)},${yOf(p.v).toFixed(1)}`);
              const pathD =
                s.values.length === 1
                  ? `M${linePts[0]} L${linePts[0]}`
                  : `M${linePts.join(' L')}`;
              const firstX = xOf(s.values[0].ts).toFixed(1);
              const lastX = xOf(s.values[s.values.length - 1].ts).toFixed(1);
              const baseY = (pad.top + plotH).toFixed(1);
              const areaD = `${pathD} L${lastX},${baseY} L${firstX},${baseY} Z`;

              return (
                <g key={s.key}>
                  {s.fill && s.values.length > 1 && (
                    <path d={areaD} fill={`url(#${gradPrefix}-${s.key})`} />
                  )}
                  <path
                    d={pathD}
                    fill="none"
                    stroke={s.color}
                    strokeWidth={1.75}
                    strokeLinejoin="round"
                    strokeLinecap="round"
                    strokeDasharray={s.dashed ? '4 3' : undefined}
                  />
                  {s.values.length === 1 && (
                    <circle
                      cx={xOf(s.values[0].ts)}
                      cy={yOf(s.values[0].v)}
                      r={3}
                      fill={s.color}
                    />
                  )}
                </g>
              );
            })}

            {/* Clamped outlier spike indicators along top edge */}
            {clampedMarkers.map((m, idx) => (
              <polygon
                key={`spike-${idx}`}
                points={`${m.x.toFixed(1)},${(pad.top - 3).toFixed(1)} ${(m.x - 4).toFixed(1)},${(pad.top + 4.5).toFixed(1)} ${(m.x + 4).toFixed(1)},${(pad.top + 4.5).toFixed(1)}`}
                fill="var(--pg-warn-solid)"
                opacity={0.92}
              />
            ))}

            {/* Synchronized crosshair hairline & active dots */}
            {hoverX !== null && hoverX >= pad.left && hoverX <= pad.left + plotW && (
              <g pointerEvents="none">
                <line
                  x1={hoverX}
                  x2={hoverX}
                  y1={pad.top}
                  y2={pad.top + plotH}
                  stroke="var(--pg-text-muted)"
                  strokeWidth={1}
                  strokeDasharray="3 3"
                />
                {activeIndices?.map((pt, idx) =>
                  pt ? (
                    <circle
                      key={series[idx].key}
                      cx={xOf(pt.ts)}
                      cy={yOf(pt.v)}
                      r={3.5}
                      fill={series[idx].color}
                      stroke="var(--pg-surface)"
                      strokeWidth={1.5}
                    />
                  ) : null,
                )}
              </g>
            )}
          </svg>
        )}
      </div>
    </div>
  );
}
