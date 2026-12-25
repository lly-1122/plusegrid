import React, { useCallback, useLayoutEffect, useRef, useState } from 'react';

export interface UnderlineTabItem<T extends string> {
  id: T;
  label: React.ReactNode;
  icon?: React.ReactNode;
  badge?: React.ReactNode;
}

export interface UnderlineTabsProps<T extends string> {
  value: T;
  onChange: (next: T) => void;
  items: readonly UnderlineTabItem<T>[];
  className?: string;
}

/**
 * Underline sub-tab bar with a single continuous GPU-gliding 2px accent indicator.
 */
export function UnderlineTabs<T extends string>({
  value,
  onChange,
  items,
  className = '',
}: UnderlineTabsProps<T>) {
  const containerRef = useRef<HTMLDivElement>(null);
  const btnRefs = useRef<Map<T, HTMLButtonElement>>(new Map());
  const [bar, setBar] = useState<{ left: number; width: number; ready: boolean; animate: boolean }>({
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
      setBar((prev) => {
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
  }, [measure, items.length]);

  useLayoutEffect(() => {
    const el = containerRef.current;
    if (!el || typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(() => measure(false));
    ro.observe(el);
    btnRefs.current.forEach((b) => ro.observe(b));
    return () => ro.disconnect();
  }, [measure, items]);

  return (
    <div
      ref={containerRef}
      role="tablist"
      className={`relative border-b border-[var(--pg-border-subtle)] flex items-center gap-5 overflow-x-auto pg-no-scrollbar ${className}`}
    >
      {items.map((item) => {
        const active = item.id === value;
        return (
          <button
            key={item.id}
            ref={(node) => {
              if (node) btnRefs.current.set(item.id, node);
              else btnRefs.current.delete(item.id);
            }}
            type="button"
            role="tab"
            aria-selected={active}
            onClick={() => onChange(item.id)}
            className={`relative pb-2.5 pt-1 text-[13px] font-medium flex items-center gap-2 whitespace-nowrap outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)] rounded-t-[6px] active:scale-[0.97] transition-[color,transform] duration-150 motion-reduce:transition-none ${
              active
                ? `${bar.ready ? '' : 'border-b-2 border-[var(--pg-accent)] -mb-px'} text-[var(--pg-text)]`
                : 'text-[var(--pg-text-muted)] hover:text-[var(--pg-text-secondary)]'
            }`}
          >
            {item.icon && <span className="shrink-0 flex items-center">{item.icon}</span>}
            <span>{item.label}</span>
            {item.badge}
          </button>
        );
      })}

      {bar.ready && (
        <span
          aria-hidden="true"
          style={{
            width: `${bar.width}px`,
            transform: `translate3d(${bar.left}px, 0, 0)`,
          }}
          className={`pointer-events-none absolute bottom-0 left-0 h-[2px] rounded-full bg-[var(--pg-accent)] ${
            bar.animate
              ? 'transition-[transform,width] duration-[230ms] ease-[cubic-bezier(0.22,1,0.36,1)] motion-reduce:transition-none'
              : ''
          }`}
        />
      )}
    </div>
  );
}
