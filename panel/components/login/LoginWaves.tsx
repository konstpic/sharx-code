"use client";

import { useEffect, useRef } from "react";

/** Wrapped's folded ribbons, centered on the form. Paint the soft glow at low
 * resolution and keep the individual strands crisp on the foreground canvas. */
function createRibbonPainter(canvas: HTMLCanvasElement) {
  const ctx = canvas.getContext("2d");
  const halo = document.createElement("canvas");
  const glow = halo.getContext("2d");
  if (!ctx || !glow) return;

  const steps = 128;
  const path = new Float32Array((steps + 1) * 3);
  const { sin, cos } = Math;
  let width = 0, height = 0;
  let accent = "", light = false;

  function resize() {
    width = canvas.clientWidth;
    height = canvas.clientHeight;
    if (!width || !height) return;
    const ratio = Math.min(window.devicePixelRatio || 1, 2, 2560 / width, Math.sqrt(2300000 / (width * height)));
    canvas.width = Math.round(width * ratio);
    canvas.height = Math.round(height * ratio);
    halo.width = Math.ceil(width / 7);
    halo.height = Math.ceil(height / 7);
  }

  function palette() {
    accent = getComputedStyle(canvas).color;
    light = document.documentElement.dataset.theme === "light";
  }

  function strand(c: CanvasRenderingContext2D, k: number, weight: number, alpha: number) {
    c.beginPath();
    c.globalAlpha = alpha;
    c.lineWidth = weight;
    for (let j = 0; j <= steps; j++) {
      const i = j * 3;
      c.lineTo(width * j / steps, path[i] + k * (path[i + 1] + k * path[i + 2]));
    }
    c.stroke();
  }

  function draw(t: number) {
    if (!width || !height || !ctx || !glow) return;
    const scale = Math.min(height * 0.79, 690, Math.max(575, width * 0.52));
    const middle = height * 0.5 + Math.min(height * 0.064, 50);
    const compact = width < 650;
    for (const c of [ctx, glow]) {
      c.setTransform(c.canvas.width / width, 0, 0, c.canvas.height / height, 0, 0);
      c.clearRect(0, 0, width, height);
      c.lineJoin = "round";
      c.globalCompositeOperation = light ? "source-over" : "lighter";
      c.strokeStyle = accent;
    }
    // Offset the phase along each strand so the folds pass through each other.
    for (let b = 0; b < 4; b++) {
      const phase = b * 1.72;
      for (let j = 0; j <= steps; j++) {
        const dx = j / steps - 0.5;
        const x = 0.5 + dx * (compact ? 0.9 : 1);
        const sweep = 0.132 * sin((x - 0.5) * 8.3 + 0.46 * sin(t * 0.38))
          + 0.042 * sin(x * 13 - t * 0.34);
        const fold = 0.129 * sin(x * 8 + t * 0.47 + phase)
          + 0.082 * cos(x * 14 - t * 0.54 + phase * 0.79)
          + 0.035 * sin(x * 6 + t * 0.4 + b * 1.23);
        path[j * 3] = middle + scale * (sweep + (0.46 + Math.abs(dx)) * fold);
        path[j * 3 + 1] = scale * (0.077 + 0.06 * sin(x * 6.6 - t * 0.35 + b * 0.83)
          + 0.025 * cos(x * 13 + t * 0.7 + phase));
        path[j * 3 + 2] = scale * 0.022 * cos(x * 18 + t * 0.53 + phase);
      }

      for (const [size, alpha] of [[0.59, 0.018], [0.36, 0.024], [0.21, 0.037], [0.12, 0.042], [0.066, 0.06], [0.029, 0.082]]) {
        strand(glow, 0, scale * size, light ? alpha * 0.56 : alpha);
      }
      const strands = compact ? 14 : 21;
      ctx.strokeStyle = accent;
      for (let i = -strands; i <= strands; i++) {
        const k = i / strands;
        const intensity = 0.74 + 0.26 * sin(i * 84 + b + t * 0.66);
        strand(ctx, k, 0.63 + scale * 0.0004, (0.115 + 0.19 * Math.exp(-k * k * 7)) * intensity);
      }
      strand(ctx, 0, scale * 0.012, 0.12);
      strand(ctx, 0, scale * 0.005, 0.24);
      strand(ctx, 0, 1.2, 0.77);
      if (!light) {
        ctx.strokeStyle = "white";
        strand(ctx, 0, 0.82, 0.51);
        strand(ctx, 0.06, 0.65, 0.24);
      }
      ctx.fillStyle = light ? accent : "white";
      for (let i = 0; i < 32; i++) {
        const u = (i * 0.618 + t * 0.016 + b * 0.036) % 1;
        const j = Math.floor(u * steps) * 3;
        const y = path[j] + (path[j + 3] - path[j]) * (u * steps % 1) + sin(i * 17 + b) * path[j + 1];
        ctx.globalAlpha = 0.25 + 0.22 * sin(t * 1.2 + 32 * i);
        ctx.fillRect(u * width, y, 1.3, 1.3);
      }
    }
    // Soften the broad strokes before upscaling to avoid bands on large screens.
    glow.save();
    glow.resetTransform();
    glow.globalAlpha = 1;
    glow.globalCompositeOperation = "copy";
    glow.filter = "blur(2.6px)";
    glow.drawImage(halo, 0, 0);
    glow.restore();
    ctx.globalAlpha = 1;
    ctx.globalCompositeOperation = "destination-over";
    ctx.drawImage(halo, 0, 0, width, height);
  }

  return { draw, resize, palette };
}

export function LoginWaves() {
  const ref = useRef<HTMLCanvasElement>(null);

  useEffect(() => {
    const canvas = ref.current;
    if (!canvas) return;
    const painter = createRibbonPainter(canvas);
    if (!painter) return;
    const motion = window.matchMedia("(prefers-reduced-motion: reduce)");
    let frame = 0, last = 0, time = 0;

    function tick(now: number) {
      if (document.hidden || motion.matches) return;
      if (now - last >= 31) {
        time += Math.min(now - last, 100) * 0.00065;
        last = now;
        painter?.draw(time);
      }
      frame = requestAnimationFrame(tick);
    }

    function refresh() {
      cancelAnimationFrame(frame);
      if (document.hidden) return;
      painter?.palette();
      painter?.draw(time);
      last = performance.now();
      if (!motion.matches) frame = requestAnimationFrame(tick);
    }

    const observer = new ResizeObserver(() => {
      painter.resize();
      refresh();
    });
    observer.observe(canvas);
    window.addEventListener("sharx-panel-theme", refresh);
    document.addEventListener("visibilitychange", refresh);
    motion.addEventListener("change", refresh);
    return () => {
      cancelAnimationFrame(frame);
      observer.disconnect();
      window.removeEventListener("sharx-panel-theme", refresh);
      document.removeEventListener("visibilitychange", refresh);
      motion.removeEventListener("change", refresh);
    };
  }, []);

  return <div className="login-backdrop" aria-hidden><canvas ref={ref} /></div>;
}
