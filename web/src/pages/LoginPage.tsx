import React, { useEffect, useRef, useState } from 'react';
import { Activity, ArrowRight, Eye, EyeOff, Lock, Moon, Pause, Play, Sun, User as UserIcon } from 'lucide-react';
import { api, ApiError } from '../api/client';
import { useI18n } from '../i18n';

interface LoginPageProps {
  theme: 'dark' | 'light';
  onToggleTheme: () => void;
  onSuccess: () => void;
}

const MOTION_KEY = 'pg_login_motion';

/**
 * Signal Room — a grid of node cells that a pulse wavefront sweeps across.
 * When the wave passes a cell it flares; the flare decays over a few frames.
 * A rare amber/rose cell marks an alert that resolves itself.
 * Pure 2D canvas, 30fps capped, paused when hidden, static frame when
 * `active` is false (manual pause button) or prefers-reduced-motion is on.
 * All colours come from CSS variables.
 */
function SignalCanvas({ theme, active }: { theme: 'dark' | 'light'; active: boolean }) {
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const themeRef = useRef(theme);
  themeRef.current = theme;

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;

    const reducedMotion = window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    const animate = active && !reducedMotion;
    let rafId = 0;
    let width = 0;
    let height = 0;
    let cols = 0;
    let rows = 0;
    let cell = 22;
    let lastFrame = 0;
    let phase = 0;
    let paused = false;
    let alertCol = -1;
    let alertRow = -1;
    let alertLife = 0;
    let alertCooldown = 2.5;

    const readColors = () => {
      const cs = getComputedStyle(document.documentElement);
      return {
        cell: cs.getPropertyValue('--pg-login-cell').trim() || '#315D96',
        dim: cs.getPropertyValue('--pg-login-cell-dim').trim() || 'rgba(49,93,150,0.2)',
        alert: cs.getPropertyValue('--pg-login-alert').trim() || '#C23047',
        beam: cs.getPropertyValue('--pg-login-beam').trim() || 'rgba(49,93,150,0.1)',
        ink: cs.getPropertyValue('--pg-login-ink').trim() || '#182B42',
      };
    };
    let colors = readColors();

    const resize = () => {
      const dpr = Math.min(window.devicePixelRatio || 1, 2);
      const rect = canvas.getBoundingClientRect();
      width = Math.max(1, rect.width);
      height = Math.max(1, rect.height);
      canvas.width = Math.floor(width * dpr);
      canvas.height = Math.floor(height * dpr);
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      cell = width < 520 ? 18 : 22;
      cols = Math.ceil(width / cell) + 1;
      rows = Math.ceil(height / cell) + 1;
      colors = readColors();
    };

    const draw = () => {
      ctx.clearRect(0, 0, width, height);
      const isDark = themeRef.current === 'dark';

      // Diagonal wavefront position, wraps through the grid.
      const span = cols + rows + 10;
      const front = (phase % 1) * span;

      for (let r = 0; r < rows; r++) {
        for (let c = 0; c < cols; c++) {
          const x = c * cell + cell / 2;
          const y = r * cell + cell / 2;
          // Distance behind the diagonal front (cells ahead are dim).
          const d = front - (c + r * 0.72);
          let glow = 0;
          if (d >= 0 && d < 8) glow = Math.pow(1 - d / 8, 2.1);
          else if (d >= 8 && d < 20) glow = Math.pow(1 - (d - 8) / 12, 3) * 0.42;

          const isAlert = c === alertCol && r === alertRow && alertLife > 0;
          const baseAlpha = isDark ? 0.13 : 0.17;
          const size = 4.2 + glow * 4.2;

          // Dim base cell
          ctx.fillStyle = colors.dim;
          ctx.globalAlpha = baseAlpha + glow * 0.6;
          roundRect(ctx, x - size / 2, y - size / 2, size, size, 1.6);
          ctx.fill();

          // Bright core when the wave hits
          if (glow > 0.03) {
            ctx.fillStyle = colors.cell;
            ctx.globalAlpha = Math.min(0.95, glow * 1.2);
            roundRect(ctx, x - size / 2, y - size / 2, size, size, 1.6);
            ctx.fill();
          }

          if (isAlert) {
            ctx.fillStyle = colors.alert;
            ctx.globalAlpha = Math.min(0.95, alertLife);
            const s = 4 + alertLife * 4;
            roundRect(ctx, x - s / 2, y - s / 2, s, s, 2);
            ctx.fill();
            // Halo
            ctx.globalAlpha = alertLife * 0.28;
            ctx.beginPath();
            ctx.arc(x, y, 10 + (1 - alertLife) * 12, 0, Math.PI * 2);
            ctx.fill();
          }
        }
      }

      // Soft beam trail behind the front
      ctx.globalAlpha = 1;
      const grad = ctx.createLinearGradient(0, 0, width, height);
      grad.addColorStop(0, 'transparent');
      grad.addColorStop(Math.max(0, Math.min(1, (front / span) * 0.85)), colors.beam);
      grad.addColorStop(1, 'transparent');
      ctx.fillStyle = grad;
      ctx.fillRect(0, 0, width, height);
      ctx.globalAlpha = 1;
    };

    const step = (dt: number) => {
      // One sweep every ~9 seconds.
      phase += dt / 9000;
      if (alertLife > 0) {
        alertLife -= dt / 1400;
        if (alertLife <= 0) {
          alertLife = 0;
          alertCooldown = 2.2 + Math.random() * 3.5;
        }
      } else {
        alertCooldown -= dt / 1000;
        if (alertCooldown <= 0) {
          alertCol = 2 + Math.floor(Math.random() * Math.max(1, cols - 4));
          alertRow = 2 + Math.floor(Math.random() * Math.max(1, rows - 4));
          alertLife = 1;
        }
      }
    };

    const render = (ts: number) => {
      if (paused) return;
      if (lastFrame && ts - lastFrame < 33) {
        rafId = window.requestAnimationFrame(render);
        return;
      }
      const dt = lastFrame ? Math.min(100, ts - lastFrame) : 33;
      lastFrame = ts;
      step(dt);
      draw();
      rafId = window.requestAnimationFrame(render);
    };

    const onVisibility = () => {
      paused = document.hidden;
      if (!paused && animate) {
        lastFrame = 0;
        rafId = window.requestAnimationFrame(render);
      }
    };
    document.addEventListener('visibilitychange', onVisibility);

    resize();
    const ro = new ResizeObserver(() => {
      resize();
      if (!animate) draw();
    });
    ro.observe(canvas);

    if (animate) {
      rafId = window.requestAnimationFrame(render);
    } else {
      phase = 0.42;
      draw();
    }

    return () => {
      ro.disconnect();
      document.removeEventListener('visibilitychange', onVisibility);
      if (rafId) window.cancelAnimationFrame(rafId);
    };
  }, [theme, active]);

  return <canvas ref={canvasRef} aria-hidden="true" className="pointer-events-none absolute inset-0 h-full w-full" />;
}

function roundRect(ctx: CanvasRenderingContext2D, x: number, y: number, w: number, h: number, r: number) {
  const rr = Math.min(r, w / 2, h / 2);
  ctx.beginPath();
  ctx.moveTo(x + rr, y);
  ctx.arcTo(x + w, y, x + w, y + h, rr);
  ctx.arcTo(x + w, y + h, x, y + h, rr);
  ctx.arcTo(x, y + h, x, y, rr);
  ctx.arcTo(x, y, x + w, y, rr);
  ctx.closePath();
}

export function LoginPage({ theme, onToggleTheme, onSuccess }: LoginPageProps) {
  const { locale, setLocale, t } = useI18n();
  const [username, setUsername] = useState('admin');
  const [password, setPassword] = useState('');
  const [showPassword, setShowPassword] = useState(false);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState('');
  const [focused, setFocused] = useState<'user' | 'pass' | null>(null);
  const [motion, setMotion] = useState<boolean>(() => {
    try {
      const saved = localStorage.getItem(MOTION_KEY);
      if (saved === '0') return false;
      if (saved === '1') return true;
      return !window.matchMedia('(prefers-reduced-motion: reduce)').matches;
    } catch {
      return true;
    }
  });

  const toggleMotion = () =>
    setMotion((v) => {
      const next = !v;
      try {
        localStorage.setItem(MOTION_KEY, next ? '1' : '0');
      } catch {
        // ignore storage errors
      }
      return next;
    });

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
    <div className="min-h-screen w-full flex flex-col relative overflow-hidden bg-[var(--pg-canvas)] text-[var(--pg-text)]">
      {/* Signal Room pulse-grid backdrop (manually pausable) */}
      <SignalCanvas theme={theme} active={motion} />
      <div
        aria-hidden="true"
        className="pointer-events-none absolute inset-0"
        style={{ background: 'radial-gradient(ellipse 52% 40% at 50% 36%, var(--pg-accent-soft), transparent 70%)' }}
      />

      {/* Top-right controls */}
      <div className="absolute top-5 right-5 z-20 flex items-center gap-1.5">
        <button
          type="button"
          onClick={toggleMotion}
          aria-pressed={!motion}
          className="px-2.5 py-1.5 rounded-[8px] border border-[var(--pg-border)] bg-[var(--pg-surface)] text-[11.5px] font-medium text-[var(--pg-text-secondary)] hover:text-[var(--pg-text)] hover:border-[var(--pg-border-strong)] hover:bg-[var(--pg-surface-hover)] transition-colors duration-150 whitespace-nowrap flex items-center gap-1.5"
        >
          {motion ? <Pause className="w-3.5 h-3.5" /> : <Play className="w-3.5 h-3.5" />}
          {motion ? t('login.motionPause') : t('login.motionPlay')}
        </button>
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

      {/* Centered console login */}
      <div className="relative z-10 flex-1 flex items-center justify-center px-4 py-10">
        <div className="w-full max-w-[400px]">
          <div className="flex flex-col items-center mb-6">
            <div className="w-11 h-11 rounded-[14px] bg-[var(--pg-accent-soft)] border border-[var(--pg-accent-border)] flex items-center justify-center text-[var(--pg-accent)]">
              <Activity className="w-5 h-5" strokeWidth={2.2} />
            </div>
            <h1 className="mt-3 text-[22px] font-semibold tracking-tight leading-none text-[var(--pg-text)]">
              PulseGrid
            </h1>
            <p className="mt-1.5 text-[12px] text-[var(--pg-text-secondary)]">{t('login.subtitle')}</p>
          </div>

          <form onSubmit={handleSubmit} className="pg-card p-6 sm:p-7 space-y-4">
            {error && (
              <div
                role="alert"
                className="rounded-[10px] bg-[var(--pg-danger-soft)] border border-[var(--pg-danger-border)] px-3.5 py-2.5 text-[12px] font-medium text-[var(--pg-danger)]"
              >
                {error}
              </div>
            )}

            <div>
              <label htmlFor="pg-login-user" className="block text-[12px] font-medium text-[var(--pg-text-secondary)] mb-1.5">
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
              <label htmlFor="pg-login-pass" className="block text-[12px] font-medium text-[var(--pg-text-secondary)] mb-1.5">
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
              {!loading && <ArrowRight className="w-4 h-4 transition-transform duration-150 group-hover:translate-x-0.5" />}
            </button>
          </form>

          <p className="mt-4 text-center text-[11px] text-[var(--pg-text-muted)]">{t('login.sessionNote')}</p>
        </div>
      </div>
    </div>
  );
}
