import { useEffect, useState } from 'react';

export type ViewportTier = 'mobile' | 'compact' | 'desktop';

function detectTier(): ViewportTier {
  if (typeof window === 'undefined') return 'desktop';
  const w = window.innerWidth;
  if (w < 768) return 'mobile';
  if (w < 1180) return 'compact';
  return 'desktop';
}

/**
 * Universal 3-tier viewport classifier:
 * - 'mobile'  (< 768px): Bottom Tab Dock + card collection views + Bottom Sheet modals
 * - 'compact' (768px..1179px): Auto-collapsed 60px sidebar rail for split-screen / tablet
 * - 'desktop' (>= 1180px): Full 224px collapsible sidebar
 */
export function useViewportTier(): {
  tier: ViewportTier;
  isMobile: boolean;
  isCompact: boolean;
  isDesktop: boolean;
} {
  const [tier, setTier] = useState<ViewportTier>(detectTier);

  useEffect(() => {
    const mqMobile = window.matchMedia('(max-width: 767px)');
    const mqCompact = window.matchMedia('(min-width: 768px) and (max-width: 1179px)');

    const sync = () => {
      if (mqMobile.matches) setTier('mobile');
      else if (mqCompact.matches) setTier('compact');
      else setTier('desktop');
    };

    sync();
    mqMobile.addEventListener('change', sync);
    mqCompact.addEventListener('change', sync);
    return () => {
      mqMobile.removeEventListener('change', sync);
      mqCompact.removeEventListener('change', sync);
    };
  }, []);

  return {
    tier,
    isMobile: tier === 'mobile',
    isCompact: tier === 'compact',
    isDesktop: tier === 'desktop',
  };
}
