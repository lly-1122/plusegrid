import { useState } from 'react';
import { BellOff, ChevronDown, X } from 'lucide-react';
import { api } from '../api/client';
import { useI18n } from '../i18n';
import type { Silence } from '../types/monitor';
import { Button, DropdownMenu, type ButtonSize } from './ui';

interface QuickMuteMenuProps {
  entityType: 'host' | 'probe' | 'container';
  entityId: string;
  entityName: string;
  activeSilence?: Silence | null;
  size?: ButtonSize;
  onChanged: () => void;
}

export function QuickMuteMenu({
  entityType,
  entityId,
  entityName,
  activeSilence,
  size = 'md',
  onChanged,
}: QuickMuteMenuProps) {
  const { t, formatDurationSec } = useI18n();
  const [busy, setBusy] = useState(false);

  const handleMute = async (minutes: number) => {
    setBusy(true);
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
    const hCls = size === 'sm' ? 'h-7 px-2' : 'h-8 px-2.5';
    return (
      <div
        className={`inline-flex items-center gap-1.5 rounded-[6px] border border-[var(--pg-warn-border)] bg-[var(--pg-warn-soft)] text-[var(--pg-warn)] text-xs whitespace-nowrap ${hCls}`}
      >
        <BellOff className="w-3.5 h-3.5 shrink-0" />
        <span className="font-medium tabular-nums">
          {t('mute.mutedLeft', { left: formatDurationSec(remainingSec) })}
        </span>
        <button
          type="button"
          disabled={busy}
          onClick={handleUnmute}
          aria-label={t('mute.endEarly')}
          title={t('mute.endEarly')}
          className="ml-0.5 p-0.5 rounded hover:bg-[var(--pg-warn-soft)] disabled:opacity-50 transition-colors duration-150"
        >
          <X className="w-3 h-3" />
        </button>
      </div>
    );
  }

  return (
    <DropdownMenu
      widthClass="min-w-[144px]"
      items={[
        { id: '1h', label: t('mute.1h'), onClick: () => handleMute(60) },
        { id: '4h', label: t('mute.4h'), onClick: () => handleMute(240) },
        { id: '24h', label: t('mute.24h'), onClick: () => handleMute(1440) },
      ]}
      trigger={({ open, toggle }) => (
        <Button
          variant="secondary"
          size={size}
          loading={busy}
          icon={<BellOff className="w-3.5 h-3.5" />}
          iconRight={<ChevronDown className="w-3 h-3 opacity-70" />}
          aria-expanded={open}
          aria-haspopup="menu"
          onClick={toggle}
        >
          {t('mute.button')}
        </Button>
      )}
    />
  );
}
