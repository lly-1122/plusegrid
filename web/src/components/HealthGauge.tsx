import React from 'react';

interface HealthGaugeProps {
  /** Ratio in [0, 1] — share of the tick ring that is filled. */
  pct: number;
  icon: React.ReactNode;
  size?: number;
}

const TICKS = 45;
const GAP_DEG = 34;

/**
 * Radial tick gauge — the monitoring counterpart of AgentMail's "Delivery health"
 * ring: 45 short square ticks arranged in a nearly-closed circle (small opening at
 * the bottom), filled proportionally, with a 40px soft disc + line icon in the centre.
 */
export function HealthGauge({ pct, icon, size = 190 }: HealthGaugeProps) {
  const cx = size / 2;
  const cy = size / 2;
  const outerR = size / 2 - 3;
  const innerR = outerR - 13;
  const startBearing = 180 + GAP_DEG / 2;
  const sweep = 360 - GAP_DEG;
  const clamped = Math.max(0, Math.min(1, Number.isFinite(pct) ? pct : 0));
  const filled = Math.round(clamped * TICKS);

  const ticks = Array.from({ length: TICKS }, (_, i) => {
    const bearing = ((startBearing + (i / (TICKS - 1)) * sweep) * Math.PI) / 180;
    const dx = Math.sin(bearing);
    const dy = -Math.cos(bearing);
    return {
      x1: cx + dx * innerR,
      y1: cy + dy * innerR,
      x2: cx + dx * outerR,
      y2: cy + dy * outerR,
      on: i < filled,
    };
  });

  return (
    <div className="relative shrink-0" style={{ width: size, height: size }} aria-hidden="true">
      <svg width={size} height={size} viewBox={`0 0 ${size} ${size}`} className="block">
        {ticks.map((t, i) => (
          <line
            key={i}
            x1={t.x1}
            y1={t.y1}
            x2={t.x2}
            y2={t.y2}
            stroke={t.on ? 'var(--pg-block)' : 'var(--pg-block-empty)'}
            strokeWidth={4}
            strokeLinecap="butt"
          />
        ))}
      </svg>
      <div className="absolute inset-0 flex items-center justify-center">
        <div className="w-10 h-10 rounded-full bg-[var(--pg-surface-elevated)] flex items-center justify-center text-[var(--pg-text-secondary)]">
          {icon}
        </div>
      </div>
    </div>
  );
}
