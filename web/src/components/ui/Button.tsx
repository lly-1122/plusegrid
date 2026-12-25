import React from 'react';
import { Loader2 } from 'lucide-react';

export type ButtonVariant = 'primary' | 'secondary' | 'ghost' | 'danger';
export type ButtonSize = 'md' | 'sm';

const VARIANT_CLS: Record<ButtonVariant, string> = {
  primary: 'pg-btn-primary border border-transparent font-medium',
  secondary:
    'pg-tactile border border-[var(--pg-border-strong)] bg-[var(--pg-surface)] text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)] hover:border-[var(--pg-text-muted)] font-medium',
  ghost:
    'pg-tactile border border-transparent bg-transparent text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)] font-medium',
  danger:
    'pg-tactile border border-transparent bg-[var(--pg-danger-solid)] text-[var(--pg-danger-fg)] hover:opacity-92 font-medium',
};

const SIZE_CLS: Record<ButtonSize, string> = {
  md: 'h-8 px-3 text-[13px] gap-1.5',
  sm: 'h-7 px-2.5 text-xs gap-1.5',
};

const ICON_SIZE_CLS: Record<ButtonSize, string> = {
  md: 'h-8 w-8',
  sm: 'h-7 w-7',
};

export interface ButtonProps extends React.ButtonHTMLAttributes<HTMLButtonElement> {
  variant?: ButtonVariant;
  size?: ButtonSize;
  loading?: boolean;
  icon?: React.ReactNode;
  iconRight?: React.ReactNode;
}

export const Button = React.forwardRef<HTMLButtonElement, ButtonProps>(function Button(
  {
    variant = 'secondary',
    size = 'md',
    loading = false,
    icon,
    iconRight,
    disabled,
    type = 'button',
    className = '',
    children,
    ...rest
  },
  ref,
) {
  return (
    <button
      ref={ref}
      type={type}
      disabled={disabled || loading}
      className={`inline-flex items-center justify-center rounded-[6px] whitespace-nowrap select-none disabled:opacity-45 disabled:pointer-events-none outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)] ${VARIANT_CLS[variant]} ${SIZE_CLS[size]} ${className}`}
      {...rest}
    >
      {loading ? (
        <Loader2 className="w-3.5 h-3.5 animate-spin shrink-0" />
      ) : icon ? (
        <span className="shrink-0 flex items-center">{icon}</span>
      ) : null}
      {children}
      {iconRight ? <span className="shrink-0 flex items-center">{iconRight}</span> : null}
    </button>
  );
});

export interface IconButtonProps extends Omit<React.ButtonHTMLAttributes<HTMLButtonElement>, 'children'> {
  /** Required accessible label — also applied as tooltip title. */
  label: string;
  variant?: Exclude<ButtonVariant, 'primary'>;
  size?: ButtonSize;
  icon: React.ReactNode;
  dangerHover?: boolean;
}

export const IconButton = React.forwardRef<HTMLButtonElement, IconButtonProps>(function IconButton(
  {
    label,
    variant = 'secondary',
    size = 'md',
    icon,
    dangerHover = false,
    type = 'button',
    className = '',
    ...rest
  },
  ref,
) {
  const hoverOverride = dangerHover
    ? 'hover:text-[var(--pg-danger)] hover:bg-[var(--pg-danger-soft)] hover:border-[var(--pg-danger-border)]'
    : '';
  return (
    <button
      ref={ref}
      type={type}
      aria-label={label}
      title={label}
      className={`inline-flex items-center justify-center shrink-0 rounded-[6px] select-none disabled:opacity-45 disabled:pointer-events-none outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)] ${VARIANT_CLS[variant]} ${ICON_SIZE_CLS[size]} ${hoverOverride} ${className}`}
      {...rest}
    >
      {icon}
    </button>
  );
});
