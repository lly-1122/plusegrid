import { useEffect, useRef } from 'react';

export interface TelemetryFieldCanvasProps {
  variant: 'login' | 'console';
  theme: 'dark' | 'light';
  paused?: boolean;
  /** Increment to emit a soft harmonic ripple wave (e.g. on input focus / typing / chip hover). */
  pulseTick?: number;
  /** Normalized [0..1] ripple origin; defaults to login pod area (0.72, 0.50). */
  pulseOrigin?: { x: number; y: number };
  /** Accelerates wave phase during sign-in submission. */
  warpActive?: boolean;
  className?: string;
}

interface RidgeParticle {
  u: number;
  v: number;
  seed: number;
  size: number;
  tone: 0 | 1 | 2; // 0 = base blue, 1 = cyan pulse, 2 = crest highlight
  ox: number;
  oy: number;
  vx: number;
  vy: number;
}

interface SwarmNode {
  rx: number;
  ry: number;
  driftX: number;
  driftY: number;
  phase: number;
  size: number;
  alpha: number;
  glyph: string | null;
  tone: 0 | 1 | 2;
  ox: number;
  oy: number;
  vx: number;
  vy: number;
}

interface RippleWave {
  xRatio: number;
  yRatio: number;
  radius: number;
  maxRadius: number;
  alpha: number;
}

const TELEMETRY_GLYPHS = ['0', '1', '·', '+', '▸', '%', '∷', '#'] as const;

function pseudoRand(seed: number): number {
  const x = Math.sin(seed * 12.9898 + 78.233) * 43758.5453;
  return x - Math.floor(x);
}

/**
 * Pure 2D Canvas "Harbor Telemetry Field" engine (zero third-party libs):
 * - Login variant: diagonal 3D-projected wave ridge (omp.sh spirit) + drifting monospace
 *   telemetry glyphs with spring-damped cursor magnetic repulsion (elygpui spirit) + input ripples.
 * - Console variant: ultra-lightweight top-horizon ambient micro-particles & subtle constellation
 *   filaments that pause automatically when hidden or reduced-motion is active.
 */
export function TelemetryFieldCanvas({
  variant,
  theme,
  paused = false,
  pulseTick = 0,
  pulseOrigin,
  warpActive = false,
  className = '',
}: TelemetryFieldCanvasProps) {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const ripplesRef = useRef<RippleWave[]>([]);
  const warpRef = useRef(warpActive);
  const prevPulseRef = useRef(pulseTick);
  const originRef = useRef(pulseOrigin ?? { x: 0.72, y: 0.5 });

  useEffect(() => {
    warpRef.current = warpActive;
  }, [warpActive]);

  useEffect(() => {
    if (pulseOrigin) {
      originRef.current = pulseOrigin;
    }
  }, [pulseOrigin]);

  useEffect(() => {
    if (pulseTick > prevPulseRef.current && !paused) {
      prevPulseRef.current = pulseTick;
      const list = ripplesRef.current;
      if (list.length < 4) {
        list.push({
          xRatio: originRef.current.x,
          yRatio: originRef.current.y,
          radius: 26,
          maxRadius: 430,
          alpha: 0.34,
        });
      }
    }
  }, [pulseTick, paused]);

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas) return;
    if (variant === 'console' && paused) return;

    const ctx = canvas.getContext('2d');
    if (!ctx) return;

    let width = 0;
    let height = 0;
    let dpr = 1;
    let rafId = 0;
    let docHidden = document.hidden;

    const pointer = {
      x: -9999,
      y: -9999,
      tx: -9999,
      ty: -9999,
      active: false,
    };

    let ridge: RidgeParticle[] = [];
    let swarm: SwarmNode[] = [];

    const buildParticles = () => {
      const isCompact = width < 860;
      if (variant === 'login') {
        const ridgeCount = isCompact ? 620 : 1320;
        ridge = Array.from({ length: ridgeCount }, (_, i) => {
          const r1 = pseudoRand(i + 1.17);
          const r2 = pseudoRand(i + 91.31);
          const r3 = pseudoRand(i + 241.73);
          const r4 = pseudoRand(i + 503.19);
          // Concentrate particles along the wave crest (v near 0) with a lush falloff slope
          const v = Math.pow(r2, 1.85);
          const tone: 0 | 1 | 2 = v < 0.18 && r3 > 0.38 ? 2 : r3 > 0.52 ? 1 : 0;
          return {
            u: -0.08 + r1 * 1.18,
            v,
            seed: r4 * Math.PI * 2,
            size: v < 0.15 ? 1.2 + r4 * 1.45 : 0.9 + r4 * 1.2,
            tone,
            ox: 0,
            oy: 0,
            vx: 0,
            vy: 0,
          };
        });

        const swarmCount = isCompact ? 56 : 112;
        swarm = Array.from({ length: swarmCount }, (_, i) => {
          const r1 = pseudoRand(i + 701.1);
          const r2 = pseudoRand(i + 811.7);
          const r3 = pseudoRand(i + 953.3);
          const r4 = pseudoRand(i + 1103.9);
          const isGlyph = r3 < 0.4;
          const glyph = isGlyph
            ? TELEMETRY_GLYPHS[Math.floor(r4 * TELEMETRY_GLYPHS.length) % TELEMETRY_GLYPHS.length]
            : null;
          const tone: 0 | 1 | 2 = r4 > 0.76 ? 2 : r4 > 0.42 ? 1 : 0;
          return {
            rx: r1,
            ry: r2,
            driftX: (r3 - 0.5) * 0.011,
            driftY: -0.004 - r4 * 0.008,
            phase: r2 * Math.PI * 2,
            size: isGlyph ? 10 + (r4 > 0.65 ? 1 : 0) : 1.05 + r4 * 1.3,
            alpha: isGlyph ? 0.22 + r4 * 0.28 : 0.24 + r4 * 0.44,
            glyph,
            tone,
            ox: 0,
            oy: 0,
            vx: 0,
            vy: 0,
          };
        });
      } else {
        // Console top-horizon subtle ambient layer
        ridge = [];
        const swarmCount = isCompact ? 22 : 38;
        swarm = Array.from({ length: swarmCount }, (_, i) => {
          const r1 = pseudoRand(i + 31.7);
          const r2 = pseudoRand(i + 67.3);
          const r3 = pseudoRand(i + 131.9);
          const r4 = pseudoRand(i + 197.1);
          const isGlyph = r3 < 0.24;
          const glyph = isGlyph
            ? TELEMETRY_GLYPHS[Math.floor(r4 * 5) % 5]
            : null;
          return {
            rx: r1,
            ry: r2 * 0.92,
            driftX: (r3 - 0.5) * 0.006,
            driftY: (r4 - 0.5) * 0.004,
            phase: r1 * Math.PI * 2,
            size: isGlyph ? 9.5 : 1.0 + r4 * 1.1,
            alpha: isGlyph ? 0.14 + r4 * 0.12 : 0.16 + r4 * 0.22,
            glyph,
            tone: r4 > 0.6 ? 1 : 0,
            ox: 0,
            oy: 0,
            vx: 0,
            vy: 0,
          };
        });
      }
    };

    const resize = () => {
      const rect = canvas.getBoundingClientRect();
      width = Math.max(1, Math.floor(rect.width));
      height = Math.max(1, Math.floor(rect.height));
      dpr = Math.min(window.devicePixelRatio || 1, 2);
      canvas.width = Math.floor(width * dpr);
      canvas.height = Math.floor(height * dpr);
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      buildParticles();
    };

    const palette =
      theme === 'dark'
        ? {
            base: [255, 138, 76] as const, // Warm ember orange
            cyan: [203, 179, 160] as const, // Sand / tan
            peak: [245, 245, 242] as const, // Warm paper crest spark
            line: [255, 122, 46] as const,
            ripple: [255, 138, 76] as const,
          }
        : {
            base: [171, 130, 118] as const, // Clay brown
            cyan: [203, 160, 120] as const, // Tan
            peak: [17, 15, 15] as const, // Carbon ink crest
            line: [171, 130, 118] as const,
            ripple: [255, 102, 0] as const,
          };

    const pickRGB = (tone: 0 | 1 | 2) =>
      tone === 2 ? palette.peak : tone === 1 ? palette.cyan : palette.base;

    let simTime = 12.4; // Non-zero initial phase for rich static frame when paused
    let lastTs = performance.now();

    const drawFrame = (dtSec: number, animate: boolean) => {
      ctx.clearRect(0, 0, width, height);

      const speedMult = warpRef.current ? 2.6 : 1.0;
      if (animate) {
        simTime += dtSec * speedMult;
      }

      // Smooth pointer interpolation
      if (pointer.active) {
        pointer.x += (pointer.tx - pointer.x) * 0.22;
        pointer.y += (pointer.ty - pointer.y) * 0.22;
      } else {
        pointer.x += (-9999 - pointer.x) * 0.08;
        pointer.y += (-9999 - pointer.y) * 0.08;
      }

      const repelRadius = variant === 'login' ? 148 : 105;
      const repelRadiusSq = repelRadius * repelRadius;
      const ripples = ripplesRef.current;

      // Advance active harmonic ripples
      if (animate && ripples.length > 0) {
        for (let i = ripples.length - 1; i >= 0; i--) {
          const rp = ripples[i];
          rp.radius += dtSec * 340;
          rp.alpha *= Math.pow(0.14, dtSec);
          if (rp.radius >= rp.maxRadius || rp.alpha < 0.012) {
            ripples.splice(i, 1);
          } else {
            ctx.beginPath();
            ctx.arc(rp.xRatio * width, rp.yRatio * height, rp.radius, 0, Math.PI * 2);
            ctx.strokeStyle = `rgba(${palette.ripple[0]}, ${palette.ripple[1]}, ${palette.ripple[2]}, ${rp.alpha.toFixed(3)})`;
            ctx.lineWidth = 1.15;
            ctx.stroke();
          }
        }
      }

      // 1. Diagonal Telemetry Wave Ridge (Login stage)
      if (variant === 'login' && ridge.length > 0) {
        const startX = width * 0.12;
        const startY = height * 1.05;
        const axisDX = width * 0.96;
        const axisDY = -height * 0.82;
        const slopeDX = width * 0.25;
        const slopeDY = height * 0.46;

        // Soft atmospheric crest glow under the particle ridge
        const crestGrad = ctx.createLinearGradient(width * 0.25, height * 0.98, width * 0.98, height * 0.30);
        const glowAlpha = theme === 'dark' ? 0.11 : 0.08;
        crestGrad.addColorStop(0, `rgba(${palette.base[0]}, ${palette.base[1]}, ${palette.base[2]}, 0)`);
        crestGrad.addColorStop(0.45, `rgba(${palette.base[0]}, ${palette.base[1]}, ${palette.base[2]}, ${glowAlpha})`);
        crestGrad.addColorStop(0.82, `rgba(${palette.cyan[0]}, ${palette.cyan[1]}, ${palette.cyan[2]}, ${glowAlpha * 1.15})`);
        crestGrad.addColorStop(1, `rgba(${palette.cyan[0]}, ${palette.cyan[1]}, ${palette.cyan[2]}, 0.02)`);

        ctx.save();
        ctx.beginPath();
        const steps = 28;
        for (let s = 0; s <= steps; s++) {
          const u = -0.05 + (s / steps) * 1.12;
          const und =
            Math.sin(u * 5.4 - simTime * 0.78) * 20 + Math.cos(u * 11.2 - simTime * 1.12) * 8;
          const gx = startX + u * axisDX;
          const gy = startY + u * axisDY + und;
          if (s === 0) ctx.moveTo(gx, gy);
          else ctx.lineTo(gx, gy);
        }
        ctx.lineTo(width * 1.1, height * 1.1);
        ctx.lineTo(0, height * 1.1);
        ctx.closePath();
        ctx.fillStyle = crestGrad;
        ctx.fill();
        ctx.restore();

        for (let i = 0; i < ridge.length; i++) {
          const p = ridge[i];
          const wave1 = Math.sin(p.u * 5.4 - simTime * 0.78 + p.seed * 0.35) * 22;
          const wave2 = Math.cos(p.u * 11.2 + p.v * 4.8 - simTime * 1.12) * 9.5;
          const undulation = (wave1 + wave2) * (1 - p.v * 0.48);

          const baseX = startX + p.u * axisDX + p.v * slopeDX;
          const baseY = startY + p.u * axisDY + p.v * slopeDY + undulation;

          if (animate) {
            const curX = baseX + p.ox;
            const curY = baseY + p.oy;
            const dx = curX - pointer.x;
            const dy = curY - pointer.y;
            const dSq = dx * dx + dy * dy;
            if (dSq < repelRadiusSq && dSq > 0.01) {
              const dist = Math.sqrt(dSq);
              const f = Math.pow(1 - dist / repelRadius, 2) * 4.6;
              p.vx += (dx / dist) * f;
              p.vy += (dy / dist) * f;
            }
            for (let r = 0; r < ripples.length; r++) {
              const rp = ripples[r];
              const rdx = curX - rp.xRatio * width;
              const rdy = curY - rp.yRatio * height;
              const rDist = Math.sqrt(rdx * rdx + rdy * rdy);
              const band = Math.abs(rDist - rp.radius);
              if (band < 34 && rDist > 1) {
                const push = (1 - band / 34) * rp.alpha * 5.2;
                p.vx += (rdx / rDist) * push;
                p.vy += (rdy / rDist) * push;
              }
            }
            p.vx = (p.vx - p.ox * 0.065) * 0.84;
            p.vy = (p.vy - p.oy * 0.065) * 0.84;
            p.ox += p.vx;
            p.oy += p.vy;
          }

          const x = baseX + p.ox;
          const y = baseY + p.oy;
          if (x < -10 || x > width + 10 || y < -10 || y > height + 10) continue;

          const crestBoost = Math.max(0, 1 - p.v * 1.12);
          const shimmer = 0.78 + 0.22 * Math.sin(simTime * 1.7 + p.seed);
          const baseAlpha = theme === 'dark' ? 0.16 + crestBoost * 0.66 : 0.12 + crestBoost * 0.46;
          const alpha = Math.min(0.95, baseAlpha * shimmer);
          const rgb = pickRGB(p.tone);

          ctx.fillStyle = `rgba(${rgb[0]}, ${rgb[1]}, ${rgb[2]}, ${alpha.toFixed(3)})`;
          // Crisp pixel square for technical precision (omp.sh nod) on crest sparks, soft circle elsewhere
          if (p.tone === 2) {
            ctx.fillRect(x - p.size * 0.5, y - p.size * 0.5, p.size * 1.15, p.size * 1.15);
          } else {
            ctx.beginPath();
            ctx.arc(x, y, p.size, 0, Math.PI * 2);
            ctx.fill();
          }
        }
      }

      // 2. Foreground Telemetry Glyph & Star Swarm + Proximity Constellation Filaments
      const positions: { x: number; y: number; alpha: number }[] = [];
      ctx.textAlign = 'center';
      ctx.textBaseline = 'middle';

      for (let i = 0; i < swarm.length; i++) {
        const s = swarm[i];
        if (animate) {
          s.rx = (s.rx + s.driftX * dtSec + 1) % 1;
          s.ry = (s.ry + s.driftY * dtSec + 1) % 1;
        }

        const baseX = s.rx * width + Math.sin(simTime * 0.55 + s.phase) * 10;
        const baseY = s.ry * height + Math.cos(simTime * 0.48 + s.phase) * 8;

        if (animate) {
          const curX = baseX + s.ox;
          const curY = baseY + s.oy;
          const dx = curX - pointer.x;
          const dy = curY - pointer.y;
          const dSq = dx * dx + dy * dy;
          if (dSq < repelRadiusSq && dSq > 0.01) {
            const dist = Math.sqrt(dSq);
            const f = Math.pow(1 - dist / repelRadius, 2) * 5.4;
            s.vx += (dx / dist) * f;
            s.vy += (dy / dist) * f;
          }
          for (let r = 0; r < ripples.length; r++) {
            const rp = ripples[r];
            const rdx = curX - rp.xRatio * width;
            const rdy = curY - rp.yRatio * height;
            const rDist = Math.sqrt(rdx * rdx + rdy * rdy);
            const band = Math.abs(rDist - rp.radius);
            if (band < 38 && rDist > 1) {
              const push = (1 - band / 38) * rp.alpha * 6.0;
              s.vx += (rdx / rDist) * push;
              s.vy += (rdy / rDist) * push;
            }
          }
          s.vx = (s.vx - s.ox * 0.055) * 0.85;
          s.vy = (s.vy - s.oy * 0.055) * 0.85;
          s.ox += s.vx;
          s.oy += s.vy;
        }

        const x = baseX + s.ox;
        const y = baseY + s.oy;
        const twinkle = 0.76 + 0.24 * Math.sin(simTime * 1.35 + s.phase);
        const alpha = s.alpha * twinkle * (theme === 'light' ? 0.82 : 1);
        const rgb = pickRGB(s.tone);

        positions.push({ x, y, alpha });

        if (s.glyph) {
          ctx.font = `500 ${s.size}px "JetBrains Mono", ui-monospace, SFMono-Regular, Menlo, Consolas, monospace`;
          ctx.fillStyle = `rgba(${rgb[0]}, ${rgb[1]}, ${rgb[2]}, ${alpha.toFixed(3)})`;
          ctx.fillText(s.glyph, x, y);
        } else {
          ctx.beginPath();
          ctx.arc(x, y, s.size, 0, Math.PI * 2);
          ctx.fillStyle = `rgba(${rgb[0]}, ${rgb[1]}, ${rgb[2]}, ${alpha.toFixed(3)})`;
          ctx.fill();
        }
      }

      // Subtle constellation filaments between neighboring swarm nodes (boosted near cursor)
      const linkDist = variant === 'login' ? 88 : 96;
      const linkDistSq = linkDist * linkDist;
      ctx.lineWidth = 0.7;
      for (let i = 0; i < positions.length; i++) {
        const a = positions[i];
        const cursorDx = a.x - pointer.x;
        const cursorDy = a.y - pointer.y;
        const nearCursor = cursorDx * cursorDx + cursorDy * cursorDy < 210 * 210;
        const maxAlpha = variant === 'login' ? (nearCursor ? 0.22 : 0.075) : nearCursor ? 0.14 : 0.055;

        for (let j = i + 1; j < positions.length; j++) {
          const b = positions[j];
          const dx = a.x - b.x;
          const dy = a.y - b.y;
          const dSq = dx * dx + dy * dy;
          if (dSq < linkDistSq) {
            const ratio = 1 - Math.sqrt(dSq) / linkDist;
            const lineAlpha = ratio * maxAlpha * (theme === 'light' ? 0.78 : 1);
            if (lineAlpha > 0.012) {
              ctx.beginPath();
              ctx.moveTo(a.x, a.y);
              ctx.lineTo(b.x, b.y);
              ctx.strokeStyle = `rgba(${palette.line[0]}, ${palette.line[1]}, ${palette.line[2]}, ${lineAlpha.toFixed(3)})`;
              ctx.stroke();
            }
          }
        }
      }
    };

    const tick = (now: number) => {
      if (paused || docHidden) {
        rafId = 0;
        return;
      }
      const dtSec = Math.min(0.05, Math.max(0.001, (now - lastTs) / 1000));
      lastTs = now;
      drawFrame(dtSec, true);
      rafId = window.requestAnimationFrame(tick);
    };

    const startLoopIfNeeded = () => {
      if (!paused && !docHidden && rafId === 0) {
        lastTs = performance.now();
        rafId = window.requestAnimationFrame(tick);
      }
    };

    resize();
    if (paused) {
      drawFrame(0.016, false);
    } else {
      startLoopIfNeeded();
    }

    const onPointerMove = (e: PointerEvent) => {
      const rect = canvas.getBoundingClientRect();
      const lx = e.clientX - rect.left;
      const ly = e.clientY - rect.top;
      if (lx >= -60 && lx <= rect.width + 60 && ly >= -60 && ly <= rect.height + 60) {
        if (!pointer.active) {
          pointer.x = lx;
          pointer.y = ly;
        }
        pointer.tx = lx;
        pointer.ty = ly;
        pointer.active = true;
      } else {
        pointer.active = false;
      }
    };

    const onPointerLeave = () => {
      pointer.active = false;
    };

    const onVisibility = () => {
      docHidden = document.hidden;
      if (docHidden && rafId !== 0) {
        window.cancelAnimationFrame(rafId);
        rafId = 0;
      } else if (!docHidden) {
        startLoopIfNeeded();
      }
    };

    const ro = new ResizeObserver(() => {
      resize();
      if (paused) {
        drawFrame(0.016, false);
      }
    });
    ro.observe(canvas);

    window.addEventListener('pointermove', onPointerMove, { passive: true });
    document.addEventListener('mouseleave', onPointerLeave);
    document.addEventListener('visibilitychange', onVisibility);

    return () => {
      if (rafId !== 0) window.cancelAnimationFrame(rafId);
      ro.disconnect();
      window.removeEventListener('pointermove', onPointerMove);
      document.removeEventListener('mouseleave', onPointerLeave);
      document.removeEventListener('visibilitychange', onVisibility);
    };
  }, [variant, theme, paused]);

  return (
    <canvas
      ref={canvasRef}
      aria-hidden="true"
      className={`pointer-events-none block select-none ${className}`}
    />
  );
}
