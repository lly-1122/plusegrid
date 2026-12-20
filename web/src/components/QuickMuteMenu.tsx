import { useEffect, useRef, useState } from 'react';
import { BellOff, ChevronDown, X } from 'lucide-react';
import { api } from '../api/client';
import { useI18n } from '../i18n';
import type { Silence } from '../types/monitor';

interface QuickMuteMenuProps {
  entityType: 'host' | 'probe' | 'container';
  entityId: string;
  entityName: string;
  activeSilence?: Silence | null;
  onChanged: () => void;
}

export function QuickMuteMenu({
  entityType,
  entityId,
  entityName,
  activeSilence,
  onChanged,
}: QuickMuteMenuProps) {
  const { t, formatDurationSec } = useI18n();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const containerRef = useRef<HTMLDivElement | null>(null);

  const presets = [
    { label: t('mute.1h'), minutes: 60 },
    { label: t('mute.4h'), minutes: 240 },
    { label: t('mute.24h'), minutes: 1440 },
  ];

  useEffect(() => {
    if (!open) return;
    const onDocClick = (e: MouseEvent) => {
      if (containerRef.current && !containerRef.current.contains(e.target as Node)) {
        setOpen(false);
      }
    };
    document.addEventListener('mousedown', onDocClick);
    return () => document.removeEventListener('mousedown', onDocClick);
  }, [open]);

  const handleMute = async (minutes: number) => {
    setBusy(true);
    setOpen(false);
    try {
      await api.createSilence({
        name: t('mute.namePrefix', { name: entityName }),
        entity_type: entityType,
        entity_id: entityId,
        duration_minutes: minutes,
        comment: `${minutes >= 60 ? `${minutes / 60}h` : `${minutes}m`}`,
      });
      onChanged();
    } finally {
      setBusy(false);
    }
  };

  const handleUnmute = async () => {
    if (!activeSilence) return;
    setBusy(true);
    try {
      await api.deleteSilence(activeSilence.id);
      onChanged();
    } finally {
      setBusy(false);
    }
  };

  if (activeSilence) {
    const remainingSec = Math.max(0, activeSilence.ends_at - Math.floor(Date.now() / 1000));
    return (
      <div className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg border border-[var(--pg-warn-border)] bg-[var(--pg-warn-soft)] text-[var(--pg-warn)] text-xs whitespace-nowrap">
        <BellOff className="w-3.5 h-3.5 shrink-0" />
        <span className="font-medium tabular-nums">
          {t('mute.mutedLeft', { left: formatDurationSec(remainingSec) })}
        </span>
        <button
          type="button"
          disabled={busy}
          onClick={handleUnmute}
          title={t('mute.endEarly')}
          className="ml-0.5 p-0.5 rounded hover:bg-[var(--pg-warn-soft)] disabled:opacity-50 transition-colors duration-150"
        >
          <X className="w-3 h-3" />
        </button>
      </div>
    );
  }

  return (
    <div ref={containerRef} className="relative inline-block">
      <button
        type="button"
        disabled={busy}
        onClick={() => setOpen((o) => !o)}
        className="px-3 py-1.5 rounded-lg border border-[var(--pg-border)] bg-[var(--pg-surface)] text-xs font-medium text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)] flex items-center gap-1.5 disabled:opacity-50 transition-colors duration-150 whitespace-nowrap"
      >
        <BellOff className="w-3.5 h-3.5" />
        {t('mute.button')}
        <ChevronDown className="w-3 h-3 opacity-70" />
      </button>

      {open && (
        <div className="absolute right-0 mt-1.5 w-36 rounded-xl border border-[var(--pg-border-strong)] bg-[var(--pg-surface)] shadow-xl py-1 z-30">
          {presets.map((p) => (
            <button
              key={p.minutes}
              type="button"
              onClick={() => handleMute(p.minutes)}
              className="w-full text-left px-3 py-1.5 text-xs text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)] transition-colors duration-150 whitespace-nowrap"
            >
              {p.label}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
