import React from 'react';

export interface EmptyStateProps {
  icon: React.ReactNode;
  title: string;
  description?: string;
  action?: React.ReactNode;
  compact?: boolean;
}

export function EmptyState({ icon, title, description, action, compact = false }: EmptyStateProps) {
  return (
    <div className={`${compact ? 'py-10 px-6' : 'py-12 px-6'} text-center flex flex-col items-center justify-center`}>
      <div className="w-10 h-10 rounded-xl bg-[var(--pg-accent-soft)] border border-[var(--pg-accent-border)] text-[var(--pg-accent)] flex items-center justify-center mb-3">
        {icon}
      </div>
      <div className="text-sm font-semibold text-[var(--pg-text)]">{title}</div>
      {description && (
        <p className="text-xs text-[var(--pg-text-secondary)] mt-1 max-w-md leading-relaxed">
          {description}
        </p>
      )}
      {action && <div className="mt-4">{action}</div>}
    </div>
  );
}
