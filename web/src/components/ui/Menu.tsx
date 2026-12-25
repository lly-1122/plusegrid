import React, { useEffect, useRef, useState } from 'react';
import { MoreHorizontal } from 'lucide-react';
import { useI18n } from '../../i18n';
import { IconButton, type ButtonSize } from './Button';

export interface MenuItem {
  id: string;
  label: string;
  desc?: string;
  icon?: React.ReactNode;
  danger?: boolean;
  disabled?: boolean;
  dividerBefore?: boolean;
  onClick: () => void;
}

export interface DropdownMenuProps {
  trigger: (props: { open: boolean; toggle: () => void }) => React.ReactNode;
  items: MenuItem[];
  align?: 'right' | 'left';
  direction?: 'down' | 'up';
  widthClass?: string;
  stopPropagation?: boolean;
}

export function DropdownMenu({
  trigger,
  items,
  align = 'right',
  direction = 'down',
  widthClass = 'min-w-[176px]',
  stopPropagation = false,
}: DropdownMenuProps) {
  const [open, setOpen] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const onPointerDown = (e: MouseEvent) => {
      if (rootRef.current && !rootRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') setOpen(false);
    };
    document.addEventListener('mousedown', onPointerDown);
    window.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onPointerDown);
      window.removeEventListener('keydown', onKeyDown);
    };
  }, [open]);

  return (
    <div
      ref={rootRef}
      className="relative inline-flex"
      onClick={stopPropagation ? (e) => e.stopPropagation() : undefined}
    >
      {trigger({ open, toggle: () => setOpen((v) => !v) })}

      {open && (
        <div
          role="menu"
          className={`pg-pop-enter absolute z-50 rounded-xl border border-[var(--pg-border)] bg-[var(--pg-surface)] p-1.5 shadow-xl ${widthClass} ${
            direction === 'up' ? 'bottom-full mb-1.5' : 'top-full mt-1.5'
          } ${
            align === 'right' ? 'right-0' : 'left-0'
          }`}
        >
          {items.map((item) => (
            <React.Fragment key={item.id}>
              {item.dividerBefore && <div className="my-1 border-t border-[var(--pg-border-subtle)]" />}
              <button
                type="button"
                role="menuitem"
                disabled={item.disabled}
                onClick={(e) => {
                  if (stopPropagation) e.stopPropagation();
                  setOpen(false);
                  item.onClick();
                }}
                className={`pg-tactile-subtle w-full px-2.5 py-1.5 rounded-[6px] text-left text-xs flex items-center gap-2 disabled:opacity-45 disabled:pointer-events-none whitespace-nowrap ${
                  item.danger
                    ? 'text-[var(--pg-danger)] hover:bg-[var(--pg-danger-soft)]'
                    : 'text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)]'
                }`}
              >
                {item.icon && <span className="shrink-0 flex items-center opacity-85">{item.icon}</span>}
                <span className="min-w-0 flex-1">
                  <span className="block font-medium leading-snug">{item.label}</span>
                  {item.desc && (
                    <span className="block text-[11px] text-[var(--pg-text-muted)] font-normal leading-snug mt-0.5 whitespace-normal">
                      {item.desc}
                    </span>
                  )}
                </span>
              </button>
            </React.Fragment>
          ))}
        </div>
      )}
    </div>
  );
}

export interface MoreMenuProps {
  items: MenuItem[];
  size?: ButtonSize;
  variant?: 'secondary' | 'ghost';
  label?: string;
  align?: 'right' | 'left';
  stopPropagation?: boolean;
  className?: string;
}

export function MoreMenu({
  items,
  size = 'md',
  variant = 'secondary',
  label,
  align = 'right',
  stopPropagation = false,
  className = '',
}: MoreMenuProps) {
  const { t } = useI18n();
  return (
    <DropdownMenu
      items={items}
      align={align}
      stopPropagation={stopPropagation}
      trigger={({ open, toggle }) => (
        <IconButton
          label={label || t('common.moreActions')}
          variant={variant}
          size={size}
          aria-expanded={open}
          aria-haspopup="menu"
          icon={<MoreHorizontal className="w-4 h-4" />}
          onClick={(e) => {
            if (stopPropagation) e.stopPropagation();
            toggle();
          }}
          className={className}
        />
      )}
    />
  );
}
