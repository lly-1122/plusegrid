import React, { createContext, useContext, useLayoutEffect, useId, useMemo, useRef, useState } from 'react';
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

export function SyncChart({
  title,
  subtitle,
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

  const pad = { top: 10, right: 16, bottom: 24, left: 54 };
  const plotW = Math.max(40, width - pad.left - pad.right);
  const plotH = Math.max(40, height - pad.top - pad.bottom);

  const primary = series[0]?.values ?? [];
  const { minTs, maxTs, yMax } = useMemo(() => {
    let lo = Infinity;
    let hi = -Infinity;
    let maxV = 0;
    for (const s of series) {
      for (const p of s.values) {
        if (p.ts < lo) lo = p.ts;
        if (p.ts > hi) hi = p.ts;
        if (Number.isFinite(p.v) && p.v > maxV) maxV = p.v;
      }
    }
    if (!Number.isFinite(lo) || !Number.isFinite(hi)) {
      return { minTs: 0, maxTs: 1, yMax: niceUpperBound(0, fixedMax, minMax) };
    }
    if (lo === hi) {
      lo -= 30;
      hi += 30;
    }
    return {
      minTs: lo,
      maxTs: hi,
      yMax: niceUpperBound(maxV, fixedMax, minMax),
    };
  }, [series, fixedMax, minMax]);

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

  const yTicks = [0, 0.25, 0.5, 0.75, 1].map((r) => yMax * r);
  const xTickCount = width < 360 ? 3 : 5;
  const xTicks = Array.from({ length: xTickCount }, (_, i) =>
    Math.round(minTs + (i / (xTickCount - 1)) * (maxTs - minTs)),
  );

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

  return (
    <div className="pg-card rounded-2xl p-4 select-none min-w-0 overflow-hidden">
      <div className="flex flex-wrap items-center justify-between gap-2 mb-2.5">
        <div className="flex items-baseline gap-2 min-w-0">
          <h3 className="text-[13px] font-semibold text-[var(--pg-text)]">
            {title}
          </h3>
          {subtitle && (
            <span className="text-[11px] text-[var(--pg-text-secondary)] truncate tabular-nums">{subtitle}</span>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-3 text-xs tabular-nums">
          {series.map((s, idx) => {
            const pt = activeIndices ? activeIndices[idx] : s.values[s.values.length - 1];
            return (
              <div key={s.key} className="flex items-center gap-1.5">
                <span
                  className="inline-block w-2 h-2 rounded-full shrink-0"
                  style={{ backgroundColor: s.color }}
                />
                <span className="text-[var(--pg-text-secondary)]">{s.label}</span>
                <span className="font-medium text-[var(--pg-text)]">
                  {pt ? formatValue(pt.v) : '—'}
                </span>
              </div>
            );
          })}
          {hoverPointTs !== null && (
            <span className="text-[11px] px-1.5 py-0.5 rounded bg-[var(--pg-surface-elevated)] text-[var(--pg-text-secondary)]">
              {formatClock(hoverPointTs, includeDate)}
            </span>
          )}
        </div>
      </div>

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
            className={onBrushRange ? 'cursor-crosshair block w-full max-w-full' : 'block w-full max-w-full'}
            onMouseMove={handleMouseMove}
            onMouseDown={handleMouseDown}
            onMouseUp={handleMouseUp}
            onMouseLeave={handleMouseLeave}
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

            {/* X axis labels */}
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
                {formatClock(ts, includeDate)}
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
