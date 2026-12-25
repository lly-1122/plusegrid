export interface SwitchProps {
  checked: boolean;
  onChange: (next: boolean) => void;
  label: string;
  disabled?: boolean;
  showText?: string;
}

/** Real accessible switch toggle with elastic spring thumb glide. */
export function Switch({ checked, onChange, label, disabled = false, showText }: SwitchProps) {
  return (
    <button
      type="button"
      role="switch"
      aria-checked={checked}
      aria-label={label}
      title={label}
      disabled={disabled}
      onClick={(e) => {
        e.stopPropagation();
        onChange(!checked);
      }}
      className="inline-flex items-center gap-2 group select-none outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)] rounded-full active:scale-[0.96] transition-transform duration-150 motion-reduce:transition-none disabled:opacity-45"
    >
      <span
        className={`relative inline-flex h-5 w-9 shrink-0 items-center rounded-full border transition-colors duration-200 ease-[cubic-bezier(0.22,1,0.36,1)] ${
          checked
            ? 'bg-[var(--pg-ok-solid)] border-transparent'
            : 'bg-[var(--pg-surface-elevated)] border-[var(--pg-border-strong)] group-hover:border-[var(--pg-text-muted)]'
        }`}
      >
        <span
          className={`inline-block h-3.5 rounded-full bg-[var(--pg-surface)] shadow-xs transition-all duration-[220ms] ease-[cubic-bezier(0.22,1,0.36,1)] motion-reduce:transition-none ${
            checked
              ? 'w-3.5 group-active:w-4 translate-x-[18px] group-active:translate-x-[16px]'
              : 'w-3.5 group-active:w-4 translate-x-[2px]'
          }`}
        />
      </span>
      {showText && (
        <span className={`text-xs whitespace-nowrap ${checked ? 'text-[var(--pg-text-secondary)]' : 'text-[var(--pg-text-muted)]'}`}>
          {showText}
        </span>
      )}
    </button>
  );
}
