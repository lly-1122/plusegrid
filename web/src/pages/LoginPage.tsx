import React, { useCallback, useEffect, useRef, useState } from 'react';
import {
  Activity,
  ArrowRight,
  Bell,
  Eye,
  EyeOff,
  Globe,
  Lock,
  Moon,
  Pause,
  Play,
  Router,
  Server,
  Sun,
  User as UserIcon,
} from 'lucide-react';
import { api, ApiError } from '../api/client';
import { TelemetryFieldCanvas } from '../components/TelemetryFieldCanvas';
import { useI18n } from '../i18n';

export type MotionMode = 'full' | 'login' | 'off';

interface LoginPageProps {
  theme: 'dark' | 'light';
  onToggleTheme: () => void;
  motionMode?: MotionMode;
  onSuccess: () => void;
}

const SCRAMBLE_CHARS = '01#%▸+:/∷*';

/**
 * Crisp 320ms character-scramble decode reveal inspired by terminal.elygpui.com.
 * Only runs once `active` is true (e.g. when the intro wing glides out from behind the login pod).
 */
function useDecodeText(target: string, active: boolean, disabled: boolean): string {
  const [display, setDisplay] = useState(target);

  useEffect(() => {
    if (!active || disabled) {
      setDisplay(target);
      return;
    }
    const chars = Array.from(target);
    const totalFrames = 14;
    let frame = 0;
    const timer = window.setInterval(() => {
      frame++;
      if (frame >= totalFrames) {
        setDisplay(target);
        window.clearInterval(timer);
        return;
      }
      const progress = frame / totalFrames;
      const resolvedCount = Math.floor(chars.length * progress);
      const next = chars
        .map((ch, idx) => {
          if (ch === '\n' || ch === ' ' || ch === '，' || ch === '。' || ch === ',') return ch;
          if (idx <= resolvedCount) return ch;
          if (idx > resolvedCount + 6) return ch;
          const pick = (idx * 7 + frame * 3) % SCRAMBLE_CHARS.length;
          return SCRAMBLE_CHARS[pick];
        })
        .join('');
      setDisplay(next);
    }, 24);
    return () => window.clearInterval(timer);
  }, [target, active, disabled]);

  return display;
}

export function LoginPage({
  theme,
  onToggleTheme,
  motionMode = 'full',
  onSuccess,
}: LoginPageProps) {
  const { locale, setLocale, t } = useI18n();
  const [username, setUsername] = useState('admin');
  const [password, setPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [focused, setFocused] = useState<'user' | 'pass' | null>(null);
  const [reducedMotion, setReducedMotion] = useState(false);
  const [localPaused, setLocalPaused] = useState(false);

  // One-shot reveal: starts tucked behind the right login pod, glides out permanently on first hover/focus
  const [introRevealed, setIntroRevealed] = useState(false);
  const [activePillarIdx, setActivePillarIdx] = useState(0);
  const [spotlightHovered, setSpotlightHovered] = useState(false);

  // Particle ripple trigger state
  const [pulseTick, setPulseTick] = useState(0);
  const [pulseOrigin, setPulseOrigin] = useState<{ x: number; y: number }>({ x: 0.72, y: 0.5 });
  const lastRippleAtRef = useRef(0);

  useEffect(() => {
    const mq = window.matchMedia('(prefers-reduced-motion: reduce)');
    setReducedMotion(mq.matches);
    const handler = (e: MediaQueryListEvent) => setReducedMotion(e.matches);
    mq.addEventListener('change', handler);
    return () => mq.removeEventListener('change', handler);
  }, []);

  const isPaused = reducedMotion || motionMode === 'off' || localPaused;
  const decodedHeadline = useDecodeText(t('login.headline'), introRevealed, isPaused);
  const headlineLines = decodedHeadline.split('\n');

  const emitRipple = useCallback(
    (x: number, y: number, throttleMs = 130) => {
      if (isPaused) return;
      const now = performance.now();
      if (now - lastRippleAtRef.current < throttleMs) return;
      lastRippleAtRef.current = now;
      setPulseOrigin({ x, y });
      setPulseTick((n) => n + 1);
    },
    [isPaused],
  );

  const triggerOneShotReveal = useCallback(() => {
    setIntroRevealed((prev) => {
      if (prev) return prev;
      return true;
    });
  }, []);

  // Emit a soft deployment ripple the first moment introRevealed flips to true
  const didEmitRevealRippleRef = useRef(false);
  useEffect(() => {
    if (introRevealed && !didEmitRevealRippleRef.current) {
      didEmitRevealRippleRef.current = true;
      emitRipple(0.64, 0.5, 0);
    }
  }, [introRevealed, emitRipple]);

  const pillars = [
    {
      idx: '01',
      title: t('login.cap.hosts'),
      desc: t('login.cap.hostsDesc'),
      icon: Server,
    },
    {
      idx: '02',
      title: t('login.cap.net'),
      desc: t('login.cap.netDesc'),
      icon: Router,
    },
    {
      idx: '03',
      title: t('login.cap.probe'),
      desc: t('login.cap.probeDesc'),
      icon: Globe,
    },
    {
      idx: '04',
      title: t('login.cap.alert'),
      desc: t('login.cap.alertDesc'),
      icon: Bell,
    },
  ] as const;

  // Auto-cycle the single-slot capability spotlight (runs on mobile immediately, and on desktop once revealed)
  useEffect(() => {
    if (isPaused || spotlightHovered) return;
    const isNarrow = typeof window !== 'undefined' && window.innerWidth < 1024;
    if (!introRevealed && !isNarrow) return;
    const timer = window.setInterval(() => {
      setActivePillarIdx((prev) => (prev + 1) % pillars.length);
    }, 3400);
    return () => window.clearInterval(timer);
  }, [introRevealed, isPaused, spotlightHovered, pillars.length]);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setLoading(true);
    emitRipple(0.72, 0.54, 0);
    try {
      await api.login(username.trim(), password);
      onSuccess();
    } catch (err) {
      if (err instanceof ApiError && err.status === 429) {
        setError(err.message);
      } else {
        setError(err instanceof Error ? err.message : t('login.failed'));
      }
    } finally {
      setLoading(false);
    }
  };

  const currentPillar = pillars[activePillarIdx] ?? pillars[0];
  const CurrentPillarIcon = currentPillar.icon;
  const totalStr = String(pillars.length).padStart(2, '0');

  return (
    <div className="pg-login-immersive relative min-h-screen w-full overflow-hidden flex flex-col justify-between text-[var(--pg-text)]">
      {/* Layer 0: Full-Viewport Dynamic Particle Wave & Telemetry Glyph Field */}
      <TelemetryFieldCanvas
        variant="login"
        theme={theme}
        paused={isPaused}
        pulseTick={pulseTick}
        pulseOrigin={pulseOrigin}
        warpActive={loading}
        className="absolute inset-0 w-full h-full z-0"
      />

      {/* Layer 1: Subtle technical micro-dot matrix texture */}
      <div
        aria-hidden="true"
        className="pg-micro-grain pointer-events-none absolute inset-0 z-[1] opacity-70"
        style={{
          maskImage: 'radial-gradient(ellipse 90% 80% at 50% 48%, #000 35%, transparent 100%)',
          WebkitMaskImage: 'radial-gradient(ellipse 90% 80% at 50% 48%, #000 35%, transparent 100%)',
        }}
      />

      {/* Top Bar: Full-Bleed Edge-to-Edge Brand Mark (left corner) + Frosted Utility Capsule (right corner) */}
      <header className="relative z-20 w-full px-5 sm:px-8 lg:px-10 pt-5 sm:pt-6 flex items-center justify-between gap-4">
        <div className="flex items-center gap-3">
          <div className="w-9 h-9 rounded-[8px] bg-[var(--pg-login-ink)] flex items-center justify-center text-[var(--pg-login-spark)]">
            <Activity className="w-4.5 h-4.5" strokeWidth={2.4} />
          </div>
          <div>
            <div className="text-[16px] font-semibold tracking-[-0.02em] leading-none text-[var(--pg-login-ink)]">
              PulseGrid
            </div>
            <div className="text-[10px] font-mono uppercase tracking-[0.16em] text-[var(--pg-login-ink-mute)] mt-1">
              {t('login.kicker')}
            </div>
          </div>
        </div>

        {/* Frosted Tactile Utility Capsule */}
        <div className="inline-flex items-center gap-1 rounded-full border border-[var(--pg-glass-border)] bg-[var(--pg-glass-bg)] backdrop-blur-md p-1 shadow-sm">
          {!reducedMotion && motionMode !== 'off' && (
            <button
              type="button"
              onClick={() => setLocalPaused((v) => !v)}
              title={localPaused ? t('login.motionPlay') : t('login.motionPause')}
              aria-label={localPaused ? t('login.motionPlay') : t('login.motionPause')}
              className="pg-tactile h-7 w-7 rounded-full flex items-center justify-center text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)]/75"
            >
              {localPaused ? <Play className="w-3.5 h-3.5" /> : <Pause className="w-3.5 h-3.5" />}
            </button>
          )}
          <button
            type="button"
            onClick={() => setLocale(locale === 'zh-CN' ? 'en-US' : 'zh-CN')}
            className="pg-tactile h-7 px-2.5 rounded-full text-[11.5px] font-mono font-medium text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)]/75 whitespace-nowrap"
          >
            {locale === 'zh-CN' ? 'EN' : '中文'}
          </button>
          <button
            type="button"
            onClick={onToggleTheme}
            title={t('layout.toggleTheme')}
            aria-label={t('layout.toggleTheme')}
            className="pg-tactile h-7 w-7 rounded-full flex items-center justify-center text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)]/75"
          >
            {theme === 'dark' ? <Sun className="w-3.5 h-3.5" /> : <Moon className="w-3.5 h-3.5" />}
          </button>
        </div>
      </header>

      {/* Main Stage: Left One-Shot Glide-Out Intro Wing (z-10) + Right Fixed-Anchor Glass Login Pod (z-20) */}
      <main className="relative z-10 w-full max-w-[1220px] mx-auto px-5 sm:px-9 py-8 my-auto grid grid-cols-1 lg:grid-cols-12 gap-10 lg:gap-12 items-center">
        {/* Left Zone (7 cols, z-10): Initially tucked behind the right login pod; glides out permanently on hover/focus */}
        <div
          aria-hidden={!introRevealed}
          className={`hidden lg:block lg:col-span-7 relative z-10 space-y-6 origin-right transition-[transform,opacity,filter] duration-[580ms] ease-[cubic-bezier(0.16,1,0.3,1)] motion-reduce:transition-none ${
            introRevealed
              ? 'opacity-100 translate-x-0 scale-100 blur-0 pointer-events-auto'
              : 'opacity-0 translate-x-[360px] scale-[0.94] blur-[4px] pointer-events-none select-none'
          }`}
        >
          {/* Live Telemetry Signal Eyebrow */}
          <div className="inline-flex items-center gap-2 rounded-full border border-[var(--pg-glass-border)] bg-[var(--pg-glass-bg)] backdrop-blur-md px-3 py-1 text-[11px] font-mono tracking-wider text-[var(--pg-text-secondary)]">
            <span
              className={`w-1.5 h-1.5 rounded-full bg-[var(--pg-ok-solid)] shrink-0 ${
                isPaused ? '' : 'pg-breathe'
              }`}
            />
            <span>{t('login.eyebrowSignal')}</span>
          </div>

          {/* Character-Decode Display Headline */}
          <div className="space-y-3.5">
            <h1 className="text-[30px] xl:text-[38px] font-semibold tracking-tight leading-[1.22] text-[var(--pg-login-ink)]">
              <span className="block">{headlineLines[0]}</span>
              {headlineLines[1] && (
                <span className="block text-[var(--pg-login-ink-mute)] mt-0.5">{headlineLines[1]}</span>
              )}
            </h1>
            <p className="text-[13.5px] leading-relaxed text-[var(--pg-login-ink-soft)] max-w-[548px]">
              {t('login.lede')}
            </p>
          </div>

          {/* Single-Slot Auto-Cycling Capability Spotlight (future-proof for 10+ modules without text bloat) */}
          <div
            onMouseEnter={() => setSpotlightHovered(true)}
            onMouseLeave={() => setSpotlightHovered(false)}
            className="max-w-[468px] rounded-xl border border-[var(--pg-glass-border)] bg-[var(--pg-glass-bg)]/80 backdrop-blur-md px-4 py-3 shadow-xs transition-colors duration-200 hover:border-[var(--pg-accent-border)]"
          >
            <div className="flex items-center justify-between gap-3">
              <div
                key={currentPillar.idx}
                className="pg-page-enter flex items-center gap-3 min-w-0 flex-1"
              >
                <div className="w-8 h-8 rounded-[6px] bg-[var(--pg-login-ink)] text-[var(--pg-login-panel)] flex items-center justify-center shrink-0">
                  <CurrentPillarIcon className="w-4 h-4" />
                </div>
                <div className="min-w-0 flex-1">
                  <div className="flex items-center gap-2">
                    <span className="text-[10.5px] font-semibold text-[var(--pg-login-ink-mute)] tabular-nums">
                      {currentPillar.idx}/{totalStr}
                    </span>
                    <span className="text-xs font-semibold text-[var(--pg-text)] truncate">
                      {currentPillar.title}
                    </span>
                  </div>
                  <div className="text-[11px] font-mono text-[var(--pg-text-muted)] truncate mt-0.5">
                    {currentPillar.desc}
                  </div>
                </div>
              </div>

              {/* Compact interactive step pills */}
              <div className="flex items-center gap-1.5 shrink-0" role="tablist">
                {pillars.map((p, idx) => {
                  const isCurrent = idx === activePillarIdx;
                  return (
                    <button
                      key={p.idx}
                      type="button"
                      role="tab"
                      aria-selected={isCurrent}
                      aria-label={p.title}
                      title={p.title}
                      onClick={() => {
                        setActivePillarIdx(idx);
                        emitRipple(0.32, 0.62, 80);
                      }}
                      className={`h-1.5 rounded-full transition-all duration-200 ease-[cubic-bezier(0.22,1,0.36,1)] outline-none focus-visible:ring-2 focus-visible:ring-[var(--pg-focus-ring)] ${
                        isCurrent
                          ? 'w-5 bg-[var(--pg-login-ink)]'
                          : 'w-1.5 bg-[var(--pg-border-strong)]/60 hover:bg-[var(--pg-text-muted)]'
                      }`}
                    />
                  );
                })}
              </div>
            </div>
          </div>
        </div>

        {/* Right Zone (5 cols, z-20): Fixed-Anchor Floating Frosted-Glass Login Pod */}
        <div
          onPointerEnter={triggerOneShotReveal}
          onFocusCapture={triggerOneShotReveal}
          className="lg:col-span-5 relative z-20 w-full max-w-[404px] mx-auto lg:ml-auto lg:mr-0"
        >
          {/* Subtle tucked back-card edge peeking from behind left side of login pod BEFORE reveal */}
          <div
            aria-hidden="true"
            className={`hidden lg:flex pointer-events-none absolute inset-y-6 -left-3.5 w-5 rounded-l-2xl border border-r-0 border-[var(--pg-glass-border)] bg-[var(--pg-glass-bg)]/60 backdrop-blur-md items-center justify-center transition-all duration-[460ms] ease-[cubic-bezier(0.16,1,0.3,1)] motion-reduce:transition-none ${
              introRevealed
                ? 'opacity-0 -translate-x-10 scale-95'
                : 'opacity-100 translate-x-0 scale-100'
            }`}
          >
            <span
              className={`w-[2px] h-10 rounded-full bg-[var(--pg-accent)]/70 ${
                isPaused ? '' : 'pg-breathe'
              }`}
            />
          </div>

          <div className="pg-glass-pod rounded-2xl overflow-hidden">
            {/* Terminal Micro Header Strip */}
            <div className="px-5 py-2.5 border-b border-[var(--pg-border-subtle)]/80 bg-[var(--pg-canvas)]/35 flex items-center justify-between gap-2">
              <div className="flex items-center gap-2 min-w-0">
                <span className="flex items-center gap-1.5" aria-hidden="true">
                  <span className="w-2 h-2 rounded-full bg-[var(--pg-accent)]/75" />
                  <span className="w-2 h-2 rounded-full bg-[var(--pg-ok-solid)]/75" />
                </span>
                <span className="text-[10.5px] font-mono tracking-wider text-[var(--pg-text-muted)] truncate">
                  {t('login.podHeader')}
                </span>
              </div>
              <span className="text-[10px] font-mono px-1.5 py-0.5 rounded border border-[var(--pg-border-subtle)] bg-[var(--pg-surface-elevated)]/75 text-[var(--pg-text-muted)] shrink-0">
                {t('login.podTtl')}
              </span>
            </div>

            {/* Sign-In Form Body */}
            <div className="p-6 sm:p-7">
              <div className="mb-5">
                <h2 className="text-[19px] font-semibold tracking-tight text-[var(--pg-text)]">
                  {t('login.welcome')}
                </h2>
                <p className="mt-1 text-xs text-[var(--pg-text-secondary)] leading-relaxed">
                  {t('login.welcomeHint')}
                </p>
              </div>

              <form onSubmit={handleSubmit} className="space-y-4">
                {error && (
                  <div
                    role="alert"
                    className="pg-pop-enter rounded-[6px] bg-[var(--pg-danger-soft)] border border-[var(--pg-danger-border)] px-3.5 py-2.5 text-xs font-medium text-[var(--pg-danger)]"
                  >
                    {error}
                  </div>
                )}

                <div>
                  <label
                    htmlFor="pg-login-user"
                    className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5"
                  >
                    {t('login.username')}
                  </label>
                  <div className="relative">
                    <UserIcon
                      className={`w-4 h-4 absolute left-3.5 top-1/2 -translate-y-1/2 pointer-events-none transition-colors duration-150 ${
                        focused === 'user' ? 'text-[var(--pg-accent)]' : 'text-[var(--pg-text-muted)]'
                      }`}
                    />
                    <input
                      id="pg-login-user"
                      type="text"
                      required
                      autoComplete="username"
                      value={username}
                      onChange={(e) => {
                        setUsername(e.target.value);
                        emitRipple(0.73, 0.44);
                      }}
                      onFocus={() => {
                        setFocused('user');
                        emitRipple(0.73, 0.44, 60);
                      }}
                      onBlur={() => setFocused(null)}
                      className="pg-input w-full h-10 rounded-[6px] pl-10 pr-3.5 text-[13.5px] bg-[var(--pg-surface-elevated)]/85"
                    />
                  </div>
                </div>

                <div>
                  <label
                    htmlFor="pg-login-pass"
                    className="block text-xs font-medium text-[var(--pg-text-secondary)] mb-1.5"
                  >
                    {t('login.password')}
                  </label>
                  <div className="relative">
                    <Lock
                      className={`w-4 h-4 absolute left-3.5 top-1/2 -translate-y-1/2 pointer-events-none transition-colors duration-150 ${
                        focused === 'pass' ? 'text-[var(--pg-accent)]' : 'text-[var(--pg-text-muted)]'
                      }`}
                    />
                    <input
                      id="pg-login-pass"
                      type={showPassword ? 'text' : 'password'}
                      required
                      autoComplete="current-password"
                      value={password}
                      onChange={(e) => {
                        setPassword(e.target.value);
                        emitRipple(0.73, 0.52);
                      }}
                      onFocus={() => {
                        setFocused('pass');
                        emitRipple(0.73, 0.52, 60);
                      }}
                      onBlur={() => setFocused(null)}
                      className="pg-input w-full h-10 rounded-[6px] pl-10 pr-11 text-[13.5px] bg-[var(--pg-surface-elevated)]/85"
                    />
                    <button
                      type="button"
                      onClick={() => setShowPassword((v) => !v)}
                      aria-label={showPassword ? t('login.hidePassword') : t('login.showPassword')}
                      title={showPassword ? t('login.hidePassword') : t('login.showPassword')}
                      className="pg-tactile absolute right-2 top-1/2 -translate-y-1/2 p-1.5 rounded-[6px] text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)]"
                    >
                      {showPassword ? <EyeOff className="w-4 h-4" /> : <Eye className="w-4 h-4" />}
                    </button>
                  </div>
                </div>

                <button
                  type="submit"
                  disabled={loading}
                  className="pg-btn-primary w-full h-10 rounded-[6px] text-[13.5px] font-semibold flex items-center justify-center gap-2 whitespace-nowrap mt-2 group select-none"
                >
                  <span>{loading ? t('login.signingIn') : t('login.signIn')}</span>
                  {!loading && (
                    <ArrowRight className="w-4 h-4 transition-transform duration-200 ease-[cubic-bezier(0.22,1,0.36,1)] group-hover:translate-x-1" />
                  )}
                </button>
              </form>

              <p className="mt-4 pt-3.5 border-t border-[var(--pg-border-subtle)]/70 text-[11.5px] text-[var(--pg-text-muted)] leading-relaxed">
                {t('login.sessionNote')}
              </p>
            </div>
          </div>

          {/* Mobile & Tablet (<1024px) Compact Single-Slot Capability Spotlight */}
          <div className="lg:hidden mt-3 rounded-xl border border-[var(--pg-glass-border)] bg-[var(--pg-glass-bg)]/80 backdrop-blur-md px-3.5 py-2.5 flex items-center justify-between gap-2.5">
            <div key={`m-${currentPillar.idx}`} className="pg-page-enter flex items-center gap-2.5 min-w-0 flex-1">
              <div className="w-7 h-7 rounded-[6px] bg-[var(--pg-login-ink)] text-[var(--pg-login-panel)] flex items-center justify-center shrink-0">
                <CurrentPillarIcon className="w-3.5 h-3.5" />
              </div>
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-1.5">
                  <span className="text-[10px] font-semibold text-[var(--pg-login-ink-mute)] tabular-nums">
                    {currentPillar.idx}/{totalStr}
                  </span>
                  <span className="text-xs font-semibold text-[var(--pg-text)] truncate">
                    {currentPillar.title}
                  </span>
                </div>
                <div className="text-[10.5px] font-mono text-[var(--pg-text-muted)] truncate">
                  {currentPillar.desc}
                </div>
              </div>
            </div>
            <div className="flex items-center gap-1 shrink-0">
              {pillars.map((p, idx) => (
                <button
                  key={p.idx}
                  type="button"
                  aria-label={p.title}
                  onClick={() => setActivePillarIdx(idx)}
                  className={`h-1.5 rounded-full transition-all duration-200 ${
                    idx === activePillarIdx ? 'w-4 bg-[var(--pg-login-ink)]' : 'w-1.5 bg-[var(--pg-border-strong)]/60'
                  }`}
                />
              ))}
            </div>
          </div>
        </div>
      </main>

      {/* Clean unobstructed bottom horizon spacer (footer clutter removed) */}
      <div className="h-6 shrink-0" aria-hidden="true" />
    </div>
  );
}
