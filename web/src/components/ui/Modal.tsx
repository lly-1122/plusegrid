import React, { useEffect } from 'react';
import { AlertTriangle, X } from 'lucide-react';
import { useI18n } from '../../i18n';
import { Button, IconButton } from './Button';

export interface ModalProps {
  title: React.ReactNode;
  subtitle?: React.ReactNode;
  icon?: React.ReactNode;
  onClose: () => void;
  maxWidthClass?: string;
  footerLeft?: React.ReactNode;
  footerRight?: React.ReactNode;
  disableEscape?: boolean;
  children: React.ReactNode;
}

/**
 * Unified modal shell:
 * - Always closes on Escape and backdrop click
 * - Accessible IconButton close X with aria-label
 * - Consistent 32px footer button alignment (left slot + right slot)
 */
export function Modal({
  title,
  subtitle,
  icon,
  onClose,
  maxWidthClass = 'max-w-lg',
  footerLeft,
  footerRight,
  disableEscape = false,
  children,
}: ModalProps) {
  const { t } = useI18n();

  useEffect(() => {
    if (disableEscape) return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener('keydown', onKeyDown);
    return () => window.removeEventListener('keydown', onKeyDown);
  }, [onClose, disableEscape]);

  return (
    <div
      role="dialog"
      aria-modal="true"
      className="fixed inset-0 z-50 flex items-end sm:items-center justify-center bg-[var(--pg-scrim)] backdrop-blur-xs p-0 sm:p-4"
      onMouseDown={(e) => {
        if (e.target === e.currentTarget) onClose();
      }}
    >
      <div
        className={`pg-card pg-modal-motion w-full ${maxWidthClass} max-h-[90dvh] sm:max-h-[92vh] rounded-t-2xl rounded-b-none sm:rounded-2xl shadow-2xl flex flex-col`}
      >
        {/* Mobile bottom-sheet grab handle indicator */}
        <div
          aria-hidden="true"
          className="sm:hidden w-9 h-1 rounded-full bg-[var(--pg-border-strong)]/55 mx-auto mt-2.5 -mb-1 shrink-0"
        />
        <div className="flex items-start justify-between gap-3 px-4 sm:px-5 py-3.5 sm:py-4 border-b border-[var(--pg-border-subtle)] rounded-t-2xl shrink-0">
          <div className="flex items-start gap-2.5 min-w-0">
            {icon && <div className="shrink-0 mt-0.5">{icon}</div>}
            <div className="min-w-0">
              <h2 className="text-[14.5px] font-semibold text-[var(--pg-text)] leading-snug">{title}</h2>
              {subtitle && (
                <p className="text-xs text-[var(--pg-text-secondary)] mt-0.5 leading-relaxed">{subtitle}</p>
              )}
            </div>
          </div>
          <IconButton
            label={t('common.close')}
            variant="ghost"
            size="sm"
            icon={<X className="w-4 h-4" />}
            onClick={onClose}
            className="-mr-1 -mt-0.5"
          />
        </div>

        <div className="flex-1 overflow-y-auto overscroll-contain">{children}</div>

        {(footerLeft || footerRight) && (
          <div className="px-4 sm:px-5 pt-3 pb-[max(0.875rem,env(safe-area-inset-bottom))] sm:py-3.5 border-t border-[var(--pg-border-subtle)] bg-[var(--pg-canvas)]/35 sm:rounded-b-2xl flex flex-wrap items-center justify-between gap-2 shrink-0">
            <div className="flex items-center gap-2">{footerLeft}</div>
            <div className="flex items-center gap-2 ml-auto">{footerRight}</div>
          </div>
        )}
      </div>
    </div>
  );
}

export interface ConfirmDialogProps {
  title: string;
  description?: string;
  confirmLabel?: string;
  danger?: boolean;
  loading?: boolean;
  onConfirm: () => void | Promise<void>;
  onCancel: () => void;
}

/** Unified in-app destructive confirmation overlay (never window.confirm). */
export function ConfirmDialog({
  title,
  description,
  confirmLabel,
  danger = true,
  loading = false,
  onConfirm,
  onCancel,
}: ConfirmDialogProps) {
  const { t } = useI18n();
  return (
    <Modal
      title={title}
      onClose={onCancel}
      maxWidthClass="max-w-sm"
      icon={
        danger ? (
          <div className="w-7 h-7 rounded-lg bg-[var(--pg-danger-soft)] border border-[var(--pg-danger-border)] text-[var(--pg-danger)] flex items-center justify-center">
            <AlertTriangle className="w-3.5 h-3.5" />
          </div>
        ) : undefined
      }
      footerRight={
        <>
          <Button variant="ghost" size="md" onClick={onCancel} disabled={loading}>
            {t('common.cancel')}
          </Button>
          <Button
            variant={danger ? 'danger' : 'primary'}
            size="md"
            loading={loading}
            onClick={onConfirm}
          >
            {confirmLabel || t('common.confirmDelete')}
          </Button>
        </>
      }
    >
      <div className="px-5 py-4 text-xs text-[var(--pg-text-secondary)] leading-relaxed">
        {description || t('common.confirmAction')}
      </div>
    </Modal>
  );
}
