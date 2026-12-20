import { useState } from 'react';
import { formatClock } from '../api/client';
import { useI18n } from '../i18n';
import type { MonitorHeartbeat } from '../types/monitor';

interface HeartbeatBarProps {
  checks: MonitorHeartbeat[];
  slots?: number;
  compact?: boolean;
}

export function HeartbeatBar({ checks, slots = 48, compact = false }: HeartbeatBarProps) {
  const { statusLabel } = useI18n();
  const [hovered, setHovered] = useState<MonitorHeartbeat | null>(null);

  const visible = checks.slice(-slots);
  const padCount = Math.max(0, slots - visible.length);

  const colorFor = (c: MonitorHeartbeat) => {
    if (!c.ok) {
      return c.status === 'degraded' ? 'bg-[var(--pg-warn-solid)]/90' : 'bg-[var(--pg-danger-solid)]/90';
    }
    if (c.status === 'degraded') {
      return 'bg-[var(--pg-warn-solid)]/85';
    }
    return 'bg-[var(--pg-ok-solid)]/85';
  };

  return (
    <div className="relative" onMouseLeave={() => setHovered(null)}>
      <div className={`flex items-center ${compact ? 'gap-[2px] h-5' : 'gap-[3px] h-7'}`}>
        {Array.from({ length: padCount }).map((_, idx) => (
          <span
            key={`empty-${idx}`}
            className="flex-1 h-full rounded-[2px] bg-[var(--pg-surface-elevated)] opacity-60"
          />
        ))}
        {visible.map((c, idx) => (
          <span
            key={`${c.ts}-${idx}`}
            onMouseEnter={() => setHovered(c)}
            className={`flex-1 h-full rounded-[2px] ${colorFor(c)} transition-transform duration-150 hover:scale-y-110 cursor-crosshair`}
          />
        ))}
      </div>

      {hovered && (
        <div className="pointer-events-none absolute right-0 -top-11 z-30 whitespace-nowrap rounded-lg border border-[var(--pg-border-strong)] bg-[var(--pg-surface)] px-2.5 py-1.5 text-[11px] shadow-lg">
          <div className="flex items-center gap-2 font-mono">
            <span className="text-[var(--pg-text-secondary)]">{formatClock(hovered.ts, true)}</span>
            <span
              className={
                !hovered.ok
                  ? 'text-[var(--pg-danger)] font-semibold'
                  : hovered.status === 'degraded'
                    ? 'text-[var(--pg-warn)] font-semibold'
                    : 'text-[var(--pg-ok)] font-semibold'
              }
            >
              {statusLabel(hovered.status)}
            </span>
            {hovered.status_code ? (
              <span className="text-[var(--pg-text-secondary)]">HTTP {hovered.status_code}</span>
            ) : null}
            <span className="text-[var(--pg-text)] tabular-nums">{hovered.latency_ms}ms</span>
          </div>
          {hovered.error && (
            <div className="text-[11px] text-[var(--pg-danger)] max-w-xs truncate mt-0.5">
              {hovered.error}
            </div>
          )}
        </div>
      )}
    </div>
  );
}
