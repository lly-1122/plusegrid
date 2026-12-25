import React from 'react';
import { Search, X } from 'lucide-react';
import { useI18n } from '../../i18n';

export interface SearchInputProps {
  value: string;
  onChange: (val: string) => void;
  placeholder?: string;
  className?: string;
}

/** Uniform 32px (h-8) search input aligned with Segmented and Button md. */
export function SearchInput({ value, onChange, placeholder, className = '' }: SearchInputProps) {
  const { t } = useI18n();
  return (
    <div className={`relative ${className}`}>
      <Search className="w-3.5 h-3.5 text-[var(--pg-text-muted)] absolute left-2.5 top-1/2 -translate-y-1/2 pointer-events-none" />
      <input
        type="text"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        placeholder={placeholder || t('common.search')}
        className="pg-input w-full h-8 rounded-[6px] pl-8 pr-7 text-xs"
      />
      {value && (
        <button
          type="button"
          onClick={() => onChange('')}
          aria-label={t('common.clear')}
          title={t('common.clear')}
          className="absolute right-1.5 top-1/2 -translate-y-1/2 p-1 rounded text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] transition-colors"
        >
          <X className="w-3 h-3" />
        </button>
      )}
    </div>
  );
}

export interface ToolbarProps {
  left?: React.ReactNode;
  right?: React.ReactNode;
  className?: string;
}

/** Standard list card top toolbar — all child controls share 32px height. */
export function Toolbar({ left, right, className = '' }: ToolbarProps) {
  return (
    <div
      className={`px-4 py-3 border-b border-[var(--pg-border-subtle)] flex flex-wrap items-center justify-between gap-2.5 ${className}`}
    >
      <div className="flex flex-wrap items-center gap-2 min-w-0 flex-1">{left}</div>
      {right && <div className="flex flex-wrap items-center gap-2 shrink-0">{right}</div>}
    </div>
  );
}
