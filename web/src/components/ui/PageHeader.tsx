import React from 'react';
import { ArrowLeft } from 'lucide-react';
import { IconButton } from './Button';

export interface PageHeaderProps {
  title: React.ReactNode;
  subtitle?: React.ReactNode;
  badges?: React.ReactNode;
  onBack?: () => void;
  backLabel?: string;
  actions?: React.ReactNode;
  compact?: boolean;
}

/**
 * Unified page header used on both list pages and detail pages.
 * Keeps back navigation, badges, metadata, and 32px action buttons perfectly aligned.
 */
export function PageHeader({
  title,
  subtitle,
  badges,
  onBack,
  backLabel,
  actions,
  compact = false,
}: PageHeaderProps) {
  return (
    <header className={`flex flex-wrap items-start justify-between gap-3 ${compact ? 'mb-4' : 'mb-5'}`}>
      <div className="flex items-start gap-3 min-w-0 flex-1">
        {onBack && (
          <IconButton
            label={backLabel || 'Back'}
            variant="secondary"
            size="md"
            icon={<ArrowLeft className="w-4 h-4" />}
            onClick={onBack}
            className="mt-0.5"
          />
        )}
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2 min-w-0">
            <h1
              className={`font-semibold tracking-tight text-[var(--pg-text)] leading-snug ${
                onBack ? 'text-[19px]' : 'text-[22px]'
              }`}
            >
              {title}
            </h1>
            {badges}
          </div>
          {subtitle && (
            <div className="mt-1 text-[12.5px] text-[var(--pg-text-secondary)] leading-relaxed min-w-0">
              {subtitle}
            </div>
          )}
        </div>
      </div>

      {actions && (
        <div className="flex items-center gap-2 shrink-0 flex-wrap">{actions}</div>
      )}
    </header>
  );
}
