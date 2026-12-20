interface MetricBarProps {
  value: number;
  warnAt?: number;
  critAt?: number;
  label?: string;
  sublabel?: string;
  compact?: boolean;
  muted?: boolean;
}

export function MetricBar({
  value,
  warnAt = 75,
  critAt = 90,
  label,
  sublabel,
  compact = false,
  muted = false,
}: MetricBarProps) {
  const pct = Number.isFinite(value) ? Math.max(0, Math.min(100, value)) : 0;
  const barColor = muted
    ? 'bg-[var(--pg-text-muted)]/35'
    : pct >= critAt
      ? 'bg-[var(--pg-danger-solid)]'
      : pct >= warnAt
        ? 'bg-[var(--pg-warn-solid)]'
        : 'bg-[var(--pg-ok-solid)]';
  const textColor = muted
    ? 'text-[var(--pg-text-secondary)]'
    : pct >= critAt
      ? 'text-[var(--pg-danger)]'
      : pct >= warnAt
        ? 'text-[var(--pg-warn)]'
        : 'text-[var(--pg-text)]';

  return (
    <div className={compact ? 'min-w-[74px]' : 'min-w-[88px]'}>
      <div className="flex items-baseline justify-between gap-1.5 text-xs leading-tight mb-1 whitespace-nowrap">
        <span className={`font-medium tabular-nums shrink-0 ${textColor}`}>
          {label ?? `${pct.toFixed(1)}%`}
        </span>
        {sublabel && (
          <span className="text-[11px] text-[var(--pg-text-secondary)] tabular-nums shrink-0">
            {sublabel}
          </span>
        )}
      </div>
      <div className="h-1.5 w-full rounded-full overflow-hidden bg-[var(--pg-surface-elevated)]">
        <div
          className={`h-full rounded-full transition-all duration-300 ${barColor}`}
          style={{ width: `${Math.max(pct > 0 ? 2 : 0, pct)}%` }}
        />
      </div>
    </div>
  );
}
