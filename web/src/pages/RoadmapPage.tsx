import { FileText } from 'lucide-react';
import type { NavTab } from '../components/Layout';
import { useI18n } from '../i18n';

export function RoadmapPage({
  tab: _tab,
}: {
  tab: Exclude<NavTab, 'overview' | 'hosts' | 'network' | 'monitors' | 'incidents'>;
}) {
  const { t } = useI18n();
  const items = [
    t('roadmap.logs.item1'),
    t('roadmap.logs.item2'),
    t('roadmap.logs.item3'),
    t('roadmap.logs.item4'),
  ];

  return (
    <div className="max-w-2xl mx-auto py-8">
      <div className="pg-card rounded-2xl p-6 sm:p-8 space-y-5">
        <div className="flex items-center gap-3.5">
          <div className="w-10 h-10 rounded-xl bg-[var(--pg-accent-soft)] border border-[var(--pg-accent-border)] text-[var(--pg-accent)] flex items-center justify-center shrink-0">
            <FileText className="w-5 h-5" />
          </div>
          <div>
            <span className="text-[11px] font-mono uppercase tracking-wider text-[var(--pg-accent)]">
              {t('roadmap.planned')}
            </span>
            <h1 className="text-lg font-semibold tracking-tight text-[var(--pg-text)]">
              {t('roadmap.logs.title')}
            </h1>
          </div>
        </div>

        <p className="text-sm text-[var(--pg-text-secondary)] leading-relaxed">
          {t('roadmap.logs.desc')}
        </p>

        <ul className="space-y-2.5 pt-3 border-t border-[var(--pg-border-subtle)]">
          {items.map((item) => (
            <li key={item} className="flex items-start gap-2.5 text-xs text-[var(--pg-text-secondary)]">
              <span className="w-1.5 h-1.5 rounded-full bg-[var(--pg-accent)] mt-1.5 shrink-0" />
              <span>{item}</span>
            </li>
          ))}
        </ul>
      </div>
    </div>
  );
}
