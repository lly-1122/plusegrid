import React, { useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { formatClock } from '../api/client';

export interface TrendSeries {
  key: string;
  label: string;
  color: string;
  values: number[];
}

interface OverviewTrendChartProps {
  bucketStarts: number[];
  bucketSec: number;
  series: TrendSeries[];
  mode: 'line' | 'bar';
  height?: number;
  emptyLabel?: string;
}

function niceStep(maxV: number): number {
  const raw = Math.max(Math.max(maxV, 1) / 4, 1);
  const exp = Math.pow(10, Math.floor(Math.log10(raw)));
  const frac = raw / exp;
  let nf: number;
  if (frac <= 1) nf = 1;
  else if (frac <= 2) nf = 2;
  else if (frac <= 5) nf = 5;
  else nf = 10;
  return nf * exp;
}

/**
 * Overview trend chart — line / bar toggle, integer count axis, hairline grid,
 * fixed 24h bucket window and a hover tooltip. Follows the AgentMail overview chart
 * recipe: borderless on canvas, muted axis labels, dashed grid, thin series strokes.
 */
export function OverviewTrendChart({
  bucketStarts,
  bucketSec,
  series,
  mode,
  height = 236,
  emptyLabel,
}: OverviewTrendChartProps) {
  const gradPrefix = useId().replace(/:/g, '');
  const containerRef = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(640);
  const [hoverIdx, setHoverIdx] = useState<number | null>(null);

  useLayoutEffect(() => {
    const el = containerRef.current;
    if (!el) return;
    const measure = () => {
      const w = Math.floor(el.getBoundingClientRect().width);
      if (w > 80) setWidth((prev) => (prev === w ? prev : w));
    };
    measure();
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver((entries) => {
      const w = Math.floor(entries[0]?.contentRect.width ?? 0);
      if (w > 80) setWidth((prev) => (prev === w ? prev : w));
    });
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const n = bucketStarts.length;

  const { yMax, ticks } = useMemo(() => {
    let maxV = 0;
    for (const s of series) {
      for (const v of s.values) {
        if (Number.isFinite(v) && v > maxV) maxV = v;
      }
    }
    const step = niceStep(maxV);
    const top = Math.max(2, Math.ceil(maxV / step) * step);
    const list: number[] = [];
    for (let v = 0; v <= top + 1e-9; v += step) list.push(Math.round(v));
    return { yMax: top, ticks: list };
  }, [series]);

  const pad = { top: 14, right: 8, bottom: 26, left: 34 };
  const plotW = Math.max(60, width - pad.left - pad.right);
  const plotH = Math.max(60, height - pad.top - pad.bottom);
  const baseY = pad.top + plotH;

  const cx = (i: number) => pad.left + ((i + 0.5) / Math.max(1, n)) * plotW;
  const yOf = (v: number) => pad.top + plotH - (Math.max(0, Math.min(yMax, v)) / Math.max(1e-9, yMax)) * plotH;
  const bucketW = plotW / Math.max(1, n);

  const labelEvery = width < 460 ? 12 : 6;
  const xTickIdx: number[] = [];
  for (let i = 0; i < n; i += labelEvery) xTickIdx.push(i);

  const pickIndex = (clientX: number, el: Element) => {
    const rect = el.getBoundingClientRect();
    const x = clientX - rect.left;
    const idx = Math.floor(((x - pad.left) / plotW) * n);
    return Math.max(0, Math.min(n - 1, idx));
  };

  const handleMove = (e: React.MouseEvent<SVGSVGElement>) => {
    setHoverIdx(pickIndex(e.clientX, e.currentTarget));
  };
  const handleTouch = (e: React.TouchEvent<SVGSVGElement>) => {
    if (e.touches.length === 0) return;
    setHoverIdx(pickIndex(e.touches[0].clientX, e.currentTarget));
  };

  if (n === 0) {
    return (
      <div
        style={{ height }}
        className="flex items-center justify-center text-xs text-[var(--pg-text-muted)] rounded-[8px] border border-dashed border-[var(--pg-border)]"
      >
        {emptyLabel}
      </div>
    );
  }

  const showDots = mode === 'line';
  const innerW = bucketW * 0.62;

  return (
    <div ref={containerRef} className="relative w-full min-w-0 select-none">
      <svg
        width={width}
        height={height}
        viewBox={`0 0 ${width} ${height}`}
        className="block w-full max-w-full"
        style={{ touchAction: 'pan-y' }}
        onMouseMove={handleMove}
        onMouseLeave={() => setHoverIdx(null)}
        onTouchStart={handleTouch}
        onTouchMove={handleTouch}
        onTouchEnd={() => setHoverIdx(null)}
        onTouchCancel={() => setHoverIdx(null)}
      >
        <defs>
          {series.map((s) => (
            <linearGradient key={s.key} id={`${gradPrefix}-${s.key}`} x1="0" y1="0" x2="0" y2="1">
              <stop offset="0%" stopColor={s.color} stopOpacity="0.14" />
              <stop offset="100%" stopColor={s.color} stopOpacity="0.01" />
            </linearGradient>
          ))}
        </defs>

        {/* Horizontal hairline grid + integer Y labels */}
        {ticks.map((tv, i) => {
          const y = yOf(tv);
          return (
            <g key={tv}>
              <line
                x1={pad.left}
                x2={pad.left + plotW}
                y1={y}
                y2={y}
                stroke="var(--pg-grid-line)"
                strokeWidth={1}
                strokeDasharray={i === 0 ? undefined : '2 4'}
              />
              <text
                x={pad.left - 9}
                y={y + 3.5}
                textAnchor="end"
                fontSize={11.5}
                fill="var(--pg-text-muted)"
                className="tabular-nums"
              >
                {tv}
              </text>
            </g>
          );
        })}

        {/* X axis time labels */}
        {xTickIdx.map((i) => (
          <text
            key={i}
            x={cx(i)}
            y={height - 6}
            textAnchor="middle"
            fontSize={11.5}
            fill="var(--pg-text-muted)"
            className="tabular-nums"
          >
            {formatClock(bucketStarts[i], false).slice(0, 5)}
          </text>
        ))}

        {/* Hover hairline */}
        {hoverIdx !== null && (
          <line
            x1={cx(hoverIdx)}
            x2={cx(hoverIdx)}
            y1={pad.top}
            y2={baseY}
            stroke="var(--pg-text-muted)"
            strokeOpacity={0.55}
            strokeWidth={1}
            strokeDasharray="3 3"
            pointerEvents="none"
          />
        )}

        {mode === 'bar'
          ? series.map((s, si) => {
              const slot = innerW / Math.max(1, series.length);
              const bw = Math.max(1.5, slot - (series.length > 1 ? 1.5 : 0));
              return (
                <g key={s.key}>
                  {s.values.map((v, i) => {
                    if (!(v > 0)) return null;
                    const x =
                      pad.left + i * bucketW + (bucketW - innerW) / 2 + si * slot + (slot - bw) / 2;
                    const y = yOf(v);
                    const h = Math.max(1, baseY - y);
                    return (
                      <rect
                        key={i}
                        x={x}
                        y={y}
                        width={bw}
                        height={h}
                        rx={Math.min(1.5, bw / 2)}
                        fill={s.color}
                        opacity={hoverIdx === null || hoverIdx === i ? 1 : 0.45}
                        className="transition-opacity duration-150"
                      />
                    );
                  })}
                </g>
              );
            })
          : series.map((s) => {
              const pts = s.values.map((v, i) => `${cx(i).toFixed(1)},${yOf(v).toFixed(1)}`);
              if (pts.length === 0) return null;
              const lineD = `M${pts.join(' L')}`;
              const areaD = `${lineD} L${cx(n - 1).toFixed(1)},${baseY.toFixed(1)} L${cx(0).toFixed(1)},${baseY.toFixed(1)} Z`;
              return (
                <g key={s.key}>
                  <path d={areaD} fill={`url(#${gradPrefix}-${s.key})`} />
                  <path
                    d={lineD}
                    fill="none"
                    stroke={s.color}
                    strokeWidth={2}
                    strokeLinejoin="round"
                    strokeLinecap="round"
                  />
                </g>
              );
            })}

        {/* Active bucket markers (line mode) */}
        {hoverIdx !== null &&
          showDots &&
          series.map((s) => (
            <circle
              key={s.key}
              cx={cx(hoverIdx)}
              cy={yOf(s.values[hoverIdx] ?? 0)}
              r={3.5}
              fill={s.color}
              stroke="var(--pg-canvas)"
              strokeWidth={1.5}
              pointerEvents="none"
            />
          ))}
      </svg>

      {hoverIdx !== null && (
        <div
          className="pointer-events-none absolute z-20 -translate-x-1/2 rounded-[8px] border border-[var(--pg-border)] bg-[var(--pg-surface)] px-2.5 py-2 text-[11px] leading-4 shadow-[var(--pg-shadow-float)] whitespace-nowrap"
          style={{
            left: Math.max(76, Math.min(width - 76, cx(hoverIdx))),
            top: 0,
          }}
        >
          <div className="text-[var(--pg-text-muted)] tabular-nums mb-1">
            {formatClock(bucketStarts[hoverIdx], false).slice(0, 5)} –{' '}
            {formatClock(bucketStarts[hoverIdx] + bucketSec, false).slice(0, 5)}
          </div>
          {series.map((s) => (
            <div key={s.key} className="flex items-center gap-1.5">
              <span
                className="inline-block w-2 h-2 rounded-[2px] shrink-0"
                style={{ backgroundColor: s.color }}
              />
              <span className="text-[var(--pg-text-secondary)]">{s.label}</span>
              <span className="ml-auto pl-4 font-medium tabular-nums text-[var(--pg-text)]">
                {s.values[hoverIdx] ?? 0}
              </span>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
