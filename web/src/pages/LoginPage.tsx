import React, { useEffect, useState } from 'react';
import {
  Activity,
  ArrowRight,
  CheckCircle2,
  AlertTriangle,
  Eye,
  EyeOff,
  Lock,
  Moon,
  Sun,
  User as UserIcon,
} from 'lucide-react';
import { api, ApiError } from '../api/client';
import { useI18n } from '../i18n';

interface LoginPageProps {
  theme: 'dark' | 'light';
  onToggleTheme: () => void;
  onSuccess: () => void;
}

function bezier(x1: number, y1: number, x2: number, y2: number): string {
  const dx = Math.max(18, (x2 - x1) * 0.52);
  return `M ${x1} ${y1} C ${x1 + dx} ${y1}, ${x2 - dx} ${y2}, ${x2} ${y2}`;
}

function LoginTopologyPreview({ reducedMotion }: { reducedMotion: boolean }) {
  const { t } = useI18n();
  const [simAlert, setSimAlert] = useState(false);

  // Subtle self-healing pulse every ~12s (disabled when prefers-reduced-motion is active)
  useEffect(() => {
    if (reducedMotion) {
      setSimAlert(false);
      return;
    }
    let resetTimer = 0;
    const cycle = () => {
      setSimAlert(true);
      resetTimer = window.setTimeout(() => setSimAlert(false), 2800);
    };
    const initialTimer = window.setTimeout(cycle, 5500);
    const interval = window.setInterval(cycle, 13000);
    return () => {
      window.clearTimeout(initialTimer);
      window.clearTimeout(resetTimer);
      window.clearInterval(interval);
    };
  }, [reducedMotion]);

  const wan = { x: 6, y: 74, w: 122, h: 62 };
  const gw = { x: 156, y: 74, w: 126, h: 62 };
  const ap = { x: 312, y: 20, w: 126, h: 60 };
  const host = { x: 312, y: 128, w: 126, h: 60 };
  const probe = { x: 468, y: 128, w: 132, h: 60 };

  const pWanGw = bezier(wan.x + wan.w, wan.y + wan.h / 2, gw.x, gw.y + gw.h / 2);
  const pGwAp = bezier(gw.x + gw.w, gw.y + gw.h / 2, ap.x, ap.y + ap.h / 2);
  const pGwHost = bezier(gw.x + gw.w, gw.y + gw.h / 2, host.x, host.y + host.h / 2);
  const pHostProbe = bezier(host.x + host.w, host.y + host.h / 2, probe.x, probe.y + probe.h / 2);

  const nodes = [
    {
      id: 'wan',
      ...wan,
      title: t('login.topo.wan'),
      sub: t('login.topo.wanSub'),
      warn: false,
    },
    {
      id: 'gw',
      ...gw,
      title: t('login.topo.gw'),
      sub: t('login.topo.gwSub'),
      warn: simAlert,
    },
    {
      id: 'ap',
      ...ap,
      title: t('login.topo.ap'),
      sub: t('login.topo.apSub'),
      warn: false,
    },
    {
      id: 'host',
      ...host,
      title: t('login.topo.host'),
      sub: t('login.topo.hostSub'),
      warn: false,
    },
    {
      id: 'probe',
      ...probe,
      title: t('login.topo.probe'),
      sub: t('login.topo.probeSub'),
      warn: false,
    },
  ];

  const edges = [
    { id: 'e1', d: pWanGw, dur: 3.4, delay: 0, warn: simAlert },
    { id: 'e2', d: pGwAp, dur: 4.0, delay: 0.7, warn: false },
    { id: 'e3', d: pGwHost, dur: 3.7, delay: 1.1, warn: simAlert },
    { id: 'e4', d: pHostProbe, dur: 4.2, delay: 1.8, warn: false },
  ];

  return (
    <div className="rounded-2xl border border-[var(--pg-border)] bg-[var(--pg-surface)]/90 shadow-sm overflow-hidden">
      <div className="px-4 py-2.5 border-b border-[var(--pg-border-subtle)] flex items-center justify-between gap-2 text-[11px]">
        <span className="font-medium text-[var(--pg-text-secondary)]">{t('login.topo.caption')}</span>
        <span className="inline-flex items-center gap-1.5 font-mono text-[var(--pg-ok)] whitespace-nowrap">
          <span className={`w-1.5 h-1.5 rounded-full bg-[var(--pg-ok-solid)] ${reducedMotion ? '' : 'pg-breathe'}`} />
          {t('layout.live')}
        </span>
      </div>

      <div className="px-3.5 py-4">
        <svg viewBox="0 0 606 206" className="w-full h-auto block select-none" aria-hidden="true">
          {/* Column micro labels */}
          <text x={8} y={12} fontSize={8.5} fontWeight={600} letterSpacing="0.06em" fill="var(--pg-text-muted)">
            {t('overview.topo.colIngress')}
          </text>
          <text x={158} y={12} fontSize={8.5} fontWeight={600} letterSpacing="0.06em" fill="var(--pg-text-muted)">
            {t('overview.topo.colNetwork')}
          </text>
          <text x={314} y={12} fontSize={8.5} fontWeight={600} letterSpacing="0.06em" fill="var(--pg-text-muted)">
            {t('overview.topo.colEdge')}
          </text>
          <text x={470} y={12} fontSize={8.5} fontWeight={600} letterSpacing="0.06em" fill="var(--pg-text-muted)">
            {t('overview.topo.colService')}
          </text>

          {/* Edges & signal pulses */}
          {edges.map((e) => (
            <g key={e.id}>
              <path
                d={e.d}
                fill="none"
                stroke={e.warn ? 'var(--pg-warn)' : 'var(--pg-border-strong)'}
                strokeWidth={1.4}
                strokeOpacity={e.warn ? 0.85 : 0.72}
                style={{ transition: 'stroke 300ms ease' }}
              />
              {!reducedMotion && (
                <circle r={2.5} fill={e.warn ? 'var(--pg-warn-solid)' : 'var(--pg-accent)'} opacity={0.9}>
                  <animateMotion dur={`${e.dur}s`} begin={`${e.delay}s`} repeatCount="indefinite" path={e.d} />
                </circle>
              )}
            </g>
          ))}

          {/* Topology nodes */}
          {nodes.map((n) => (
            <g key={n.id}>
              <rect
                x={n.x}
                y={n.y}
                width={n.w}
                height={n.h}
                rx={11}
                fill="var(--pg-surface-elevated)"
                stroke={n.warn ? 'var(--pg-warn-border)' : 'var(--pg-border)'}
                strokeWidth={n.warn ? 1.5 : 1}
                style={{ transition: 'stroke 300ms ease' }}
              />
              <circle
                cx={n.x + 13}
                cy={n.y + 20}
                r={3.5}
                fill={n.warn ? 'var(--pg-warn-solid)' : 'var(--pg-ok-solid)'}
                style={{ transition: 'fill 300ms ease' }}
              />
              <text x={n.x + 23} y={n.y + 24} fontSize={11} fontWeight={600} fill="var(--pg-text)">
                {n.title}
              </text>
              <text
                x={n.x + 11}
                y={n.y + 44}
                fontSize={9.2}
                fontFamily="ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace"
                fill={n.warn ? 'var(--pg-warn)' : 'var(--pg-text-muted)'}
              >
                {n.sub}
              </text>
            </g>
          ))}
        </svg>
      </div>

      {/* Quiet status ticker bar */}
      <div
        className={`px-4 py-2 border-t border-[var(--pg-border-subtle)] flex items-center gap-2 text-[11px] transition-colors duration-300 ${
          simAlert
            ? 'bg-[var(--pg-warn-soft)] text-[var(--pg-warn)]'
            : 'bg-[var(--pg-sidebar)] text-[var(--pg-text-secondary)]'
        }`}
      >
        {simAlert ? (
          <AlertTriangle className="w-3.5 h-3.5 shrink-0" />
        ) : (
          <CheckCircle2 className="w-3.5 h-3.5 text-[var(--pg-ok)] shrink-0" />
        )}
        <span className="truncate">{simAlert ? t('login.topo.eventWarn') : t('login.topo.eventOk')}</span>
      </div>
    </div>
  );
}

export function LoginPage({ theme, onToggleTheme, onSuccess }: LoginPageProps) {
  const { locale, setLocale, t } = useI18n();
  const [username, setUsername] = useState('admin');
  const [password, setPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [focused, setFocused] = useState<'user' | 'pass' | null>(null);
  const [reducedMotion, setReducedMotion] = useState(false);

  useEffect(() => {
    const mq = window.matchMedia('(prefers-reduced-motion: reduce)');
    setReducedMotion(mq.matches);
    const handler = (e: MediaQueryListEvent) => setReducedMotion(e.matches);
    mq.addEventListener('change', handler);
    return () => mq.removeEventListener('change', handler);
  }, []);

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    setLoading(true);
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

  return (
    <div className="min-h-screen w-full grid grid-cols-1 lg:grid-cols-[minmax(0,1.38fr)_minmax(380px,1fr)] bg-[var(--pg-canvas)] text-[var(--pg-text)]">
      {/* Left Stage (~58%): Brand + Request-Path Topology */}
      <section className="pg-stage relative overflow-hidden flex flex-col justify-between px-6 py-7 sm:px-10 sm:py-9 xl:px-14 xl:py-11">
        {/* Subtle masked grid background */}
        <div
          aria-hidden="true"
          className="pg-stage-rule pointer-events-none absolute inset-0 opacity-60"
          style={{
            maskImage: 'radial-gradient(ellipse 85% 75% at 45% 45%, #000 30%, transparent 100%)',
            WebkitMaskImage: 'radial-gradient(ellipse 85% 75% at 45% 45%, #000 30%, transparent 100%)',
          }}
        />

        {/* Brand header */}
        <div className="relative z-10 flex items-center justify-between gap-3">
          <div className="flex items-center gap-3">
            <div className="w-9 h-9 rounded-[11px] bg-[var(--pg-accent-soft)] border border-[var(--pg-accent-border)] flex items-center justify-center text-[var(--pg-accent)]">
              <Activity className="w-4.5 h-4.5" strokeWidth={2.2} />
            </div>
            <div>
              <div className="text-[15px] font-semibold tracking-tight leading-none text-[var(--pg-login-ink)]">
                PulseGrid
              </div>
              <div className="text-[10.5px] font-mono uppercase tracking-wider text-[var(--pg-login-ink-mute)] mt-1">
                {t('login.kicker')}
              </div>
            </div>
          </div>

          {/* Mobile-only theme & language toggle */}
          <div className="flex lg:hidden items-center gap-1.5">
            <button
              type="button"
              onClick={() => setLocale(locale === 'zh-CN' ? 'en-US' : 'zh-CN')}
              className="px-2.5 py-1.5 rounded-[8px] border border-[var(--pg-border)] bg-[var(--pg-surface)] text-[11.5px] font-medium text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] transition-colors duration-150 whitespace-nowrap"
            >
              {locale === 'zh-CN' ? 'EN' : '中文'}
            </button>
            <button
              type="button"
              onClick={onToggleTheme}
              title={t('layout.toggleTheme')}
              aria-label={t('layout.toggleTheme')}
              className="p-1.5 rounded-[8px] border border-[var(--pg-border)] bg-[var(--pg-surface)] text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] transition-colors duration-150"
            >
              {theme === 'dark' ? <Sun className="w-4 h-4" /> : <Moon className="w-4 h-4" />}
            </button>
          </div>
        </div>

        {/* Center copy + shared request-path topology */}
        <div className="relative z-10 my-7 lg:my-0 max-w-[590px] w-full space-y-6">
          <div className="space-y-3">
            <h1 className="text-[26px] sm:text-[31px] xl:text-[34px] font-semibold tracking-tight leading-[1.2] text-[var(--pg-login-ink)] whitespace-pre-line">
              {t('login.headline')}
            </h1>
            <p className="text-[13.5px] leading-relaxed text-[var(--pg-login-ink-soft)] max-w-[490px]">
              {t('login.lede')}
            </p>
          </div>

          <div className="hidden sm:block">
            <LoginTopologyPreview reducedMotion={reducedMotion} />
          </div>
        </div>

        {/* Quiet footer colophon */}
        <div className="relative z-10 hidden lg:flex flex-wrap items-center gap-x-4 gap-y-1 text-[11.5px] text-[var(--pg-login-ink-mute)]">
          <span>{t('login.stageMeta')}</span>
          <span aria-hidden="true">·</span>
          <span>{t('login.fact.stream')}</span>
          <span aria-hidden="true">·</span>
          <span>{t('login.fact.local')}</span>
        </div>
      </section>

      {/* Right Panel (~42%): Solid Operator Sign-in Console */}
      <section className="pg-console relative border-t lg:border-t-0 lg:border-l border-[var(--pg-border)] flex flex-col justify-between px-6 py-8 sm:px-10 sm:py-9">
        {/* Desktop top-right minimal utility cluster */}
        <div className="hidden lg:flex items-center justify-end gap-1.5">
          <button
            type="button"
            onClick={() => setLocale(locale === 'zh-CN' ? 'en-US' : 'zh-CN')}
            className="px-2.5 py-1.5 rounded-[8px] border border-[var(--pg-border)] bg-[var(--pg-surface)] text-[11.5px] font-medium text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:border-[var(--pg-border-strong)] hover:bg-[var(--pg-surface-hover)] transition-colors duration-150 whitespace-nowrap"
          >
            {locale === 'zh-CN' ? 'EN' : '中文'}
          </button>
          <button
            type="button"
            onClick={onToggleTheme}
            title={t('layout.toggleTheme')}
            aria-label={t('layout.toggleTheme')}
            className="p-1.5 rounded-[8px] border border-[var(--pg-border)] bg-[var(--pg-surface)] text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:border-[var(--pg-border-strong)] hover:bg-[var(--pg-surface-hover)] transition-colors duration-150"
          >
            {theme === 'dark' ? <Sun className="w-4 h-4" /> : <Moon className="w-4 h-4" />}
          </button>
        </div>

        {/* Centered solid sign-in form */}
        <div className="w-full max-w-[348px] mx-auto my-auto py-4">
          <div className="mb-6">
            <h2 className="text-[20px] font-semibold tracking-tight text-[var(--pg-text)]">
              {t('login.welcome')}
            </h2>
            <p className="mt-1.5 text-[12.5px] text-[var(--pg-text-secondary)]">
              {t('login.welcomeHint')}
            </p>
          </div>

          <form onSubmit={handleSubmit} className="space-y-4">
            {error && (
              <div
                role="alert"
                className="rounded-[10px] bg-[var(--pg-danger-soft)] border border-[var(--pg-danger-border)] px-3.5 py-2.5 text-[12px] font-medium text-[var(--pg-danger)]"
              >
                {error}
              </div>
            )}

            <div>
              <label
                htmlFor="pg-login-user"
                className="block text-[12px] font-medium text-[var(--pg-text-secondary)] mb-1.5"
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
                  onChange={(e) => setUsername(e.target.value)}
                  onFocus={() => setFocused('user')}
                  onBlur={() => setFocused(null)}
                  className="pg-input w-full rounded-[10px] pl-10 pr-3.5 py-2.5 text-[13.5px]"
                />
              </div>
            </div>

            <div>
              <label
                htmlFor="pg-login-pass"
                className="block text-[12px] font-medium text-[var(--pg-text-secondary)] mb-1.5"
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
                  onChange={(e) => setPassword(e.target.value)}
                  onFocus={() => setFocused('pass')}
                  onBlur={() => setFocused(null)}
                  className="pg-input w-full rounded-[10px] pl-10 pr-11 py-2.5 text-[13.5px]"
                  autoFocus
                />
                <button
                  type="button"
                  onClick={() => setShowPassword((v) => !v)}
                  aria-label={showPassword ? t('login.hidePassword') : t('login.showPassword')}
                  title={showPassword ? t('login.hidePassword') : t('login.showPassword')}
                  className="absolute right-2 top-1/2 -translate-y-1/2 p-1.5 rounded-[6px] text-[var(--pg-text-muted)] hover:text-[var(--pg-text)] hover:bg-[var(--pg-surface-hover)] transition-colors duration-150"
                >
                  {showPassword ? <EyeOff className="w-4 h-4" /> : <Eye className="w-4 h-4" />}
                </button>
              </div>
            </div>

            <button
              type="submit"
              disabled={loading}
              className="pg-btn-primary w-full py-2.5 rounded-[10px] text-[13.5px] font-semibold flex items-center justify-center gap-2 whitespace-nowrap mt-2 group"
            >
              {loading ? t('login.signingIn') : t('login.signIn')}
              {!loading && (
                <ArrowRight className="w-4 h-4 transition-transform duration-150 group-hover:translate-x-0.5" />
              )}
            </button>
          </form>

          <p className="mt-5 text-[11.5px] text-[var(--pg-text-muted)] leading-relaxed">
            {t('login.sessionNote')}
          </p>
        </div>

        {/* Spacer for balanced vertical alignment */}
        <div className="hidden lg:block h-7" aria-hidden="true" />
      </section>
    </div>
  );
}
