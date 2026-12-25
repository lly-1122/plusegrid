import React, { useCallback, useLayoutEffect, useRef, useState } from 'react';

export interface SegmentedOption<T extends string> {
  value: T;
  label: React.ReactNode;
  title?: string;
}

export interface SegmentedProps<T extends string> {
  value: T;
  onChange: (next: T) => void;
  options: readonly SegmentedOption<T>[];
  size?: 'md' | 'sm';
  fullWidth?: boolean;
  className?: string;
}

/**
 * Uniform height segmented selector with real GPU-gliding active pill indicator:
 * - md: 32px outer height (h-8), matching Button md and Toolbar inputs
 * - sm: 28px outer height (h-7), matching Button sm
 */
export function Segmented<T extends string>({
  value,
  onChange,
  options,
  size = 'md',
  fullWidth = false,
  className = '',
}: SegmentedProps<T>) {
  const outerH = size === 'md' ? 'h-8' : 'h-7';
  const itemH = size === 'md' ? 'h-[26px] px-2.5' : 'h-[22px] px-2';
  const pillH = size === 'md' ? 'h-[26px]' : 'h-[22px]';

  const containerRef = useRef<HTMLDivElement>(null);
  const btnRefs = useRef<Map<T, HTMLButtonElement>>(new Map());
  const [pill, setPill] = useState<{ left: number; width: number; ready: boolean; animate: boolean }>({
    left: 0,
    width: 0,
    ready: false,
    animate: false,
  });

  const measure = useCallback(
    (allowAnimate: boolean) => {
      const btn = btnRefs.current.get(value);
      if (!btn) return;
      const left = btn.offsetLeft;
      const width = btn.offsetWidth;
      setPill((prev) => {
        if (prev.ready && prev.left === left && prev.width === width) {
          return allowAnimate && !prev.animate ? { ...prev, animate: true } : prev;
        }
        return {
          left,
          width,
          ready: width > 0,
          animate: prev.ready && allowAnimate,
        };
      });
    },
    [value],
  );

  useLayoutEffect(() => {
    measure(true);
  }, [measure, options.length, fullWidth, size]);

  useLayoutEffect(() => {
    const el = containerRef.current;
    if (!el || typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(() => measure(false));
    ro.observe(el);
    btnRefs.current.forEach((b) => ro.observe(b));
    return () => ro.disconnect();
  }, [measure, options]);

  return (
    <div
      ref={containerRef}
      role="tablist"
      className={`relative ${fullWidth ? 'flex w-full' : 'inline-flex max-w-full'} items-center gap-0.5 rounded-[10px] bg-[var(--pg-seg-track)] p-0.5 overflow-x-auto pg-no-scrollbar ${outerH} ${className}`}
    >
      {pill.ready && (
        <span
          aria-hidden="true"
          style={{
            width: `${pill.width}px`,
            transform: `translate3d(${pill.left}px, 0, 0)`,
          }}
          className={`pointer-events-none absolute left-0 top-1/2 -translate-y-1/2 ${pillH} rounded-[8px] bg-[var(--pg-seg-active)] shadow-[0_1px_2px_rgba(17,15,15,0.06),0_0_0_0.5px_rgba(17,15,15,0.04)] ${
            pill.animate
              ? 'transition-[transform,width] duration-[250ms] ease-[cubic-bezier(0.22,1,0.36,1)] motion-reduce:transition-none'
              : ''
          }`}
        />
      )}

      {options.map((opt) => {
        const active = opt.value === value;
        return (
          <button
            key={opt.value}
            ref={(node) => {
              if (node) btnRefs.current.set(opt.value, node);
              else btnRefs.current.delete(opt.value);
            }}
            type="button"
            role="tab"
            aria-selected={active}
            title={opt.title}
            onClick={() => onChange(opt.value)}
            className={`relative z-10 ${fullWidth ? 'flex-1 justify-center' : ''} inline-flex items-center gap-1.5 rounded-[8px] text-[13px] whitespace-nowrap tabular-nums outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)] transition-colors duration-150 motion-reduce:transition-none ${itemH} ${
              active
                ? `${pill.ready ? '' : 'bg-[var(--pg-seg-active)]'} text-[var(--pg-text)] font-medium`
                : 'text-[var(--pg-text-muted)] hover:text-[var(--pg-text-secondary)] font-normal'
            }`}
          >
            {opt.label}
          </button>
        );
      })}
    </div>
  );
}
