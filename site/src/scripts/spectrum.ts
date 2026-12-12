// The idle frame is a preview. During playback each column reads a frequency band.
const canvas = document.querySelector<HTMLCanvasElement>('#viz')!;
const ctx = canvas.getContext('2d')!;
const motion = matchMedia('(prefers-reduced-motion: reduce)');
const preview = [
  5, 8, 9, 7, 12, 15, 14, 17, 19, 16, 12, 14, 10, 9, 6, 7, 4, 6, 9, 8, 11, 14, 13, 16, 12, 11, 8, 6, 9, 10, 8,
  12, 15, 18, 16, 14, 17, 13, 10, 11, 8, 6, 4, 7, 6, 10, 12, 14, 12, 10, 12, 9, 7, 5, 8, 6, 4, 5, 3, 4,
];
let analyzer: AnalyserNode | null = null;
let bins = new Uint8Array(0);
let bands: number[] = [];
let visible = true;
let frame = 0;
let lastPaint = 0;
let colors: CanvasGradient;
let led = true;

export function toggleVisualizer() {
  led = !led;
  document.getElementById('visualizer')!.title = led ? 'Switch to Bars' : 'Switch to ClassicLED';
  draw();
}

function draw() {
  const { width, height } = canvas;
  const active = motion.matches ? null : analyzer;
  active?.getByteFrequencyData(bins);
  ctx.clearRect(0, 0, width, height);
  ctx.fillStyle = colors;
  const step = width / preview.length;
  const row = height / 22;
  for (let i = 0; i < preview.length; i++) {
    let level = preview[i];
    if (active) {
      const start = bands[i];
      const end = Math.max(start + 1, bands[i + 1]);
      let peak = 0;
      for (let j = start; j < end; j++) peak = Math.max(peak, bins[j] ?? 0);
      level = Math.max(1, Math.round(peak / 13));
    }
    const x = Math.round(i * step);
    const w = Math.max(2, Math.round(step * 0.74));
    if (led) {
      for (let j = 1; j <= level; j++) {
        ctx.fillRect(x, Math.round(height - j * row), w, Math.round(row * 0.63));
      }
      ctx.fillRect(x, Math.round(height - (level + 1.7) * row), w, Math.round(row * 0.45));
    } else {
      ctx.fillRect(x, height - level * row, w, level * row);
    }
  }
}

function animate(now: number) {
  if (now - lastPaint > 1000 / 30) {
    draw();
    lastPaint = now;
  }
  frame = requestAnimationFrame(animate);
}

export function spectrum(source: AnalyserNode | null) {
  analyzer = source;
  if (source) {
    bins = new Uint8Array(source.frequencyBinCount);
    // Nine octaves from 32 Hz to 16 kHz, with the same spacing as the scale.
    bands = Array.from({ length: preview.length + 1 }, (_, i) =>
      Math.round((32 * 2 ** ((9 * i) / preview.length) * source.fftSize) / source.context.sampleRate),
    );
  }
  refresh();
}

function refresh() {
  cancelAnimationFrame(frame);
  if (!visible || document.hidden) return;
  const ratio = Math.min(2, devicePixelRatio);
  canvas.width = Math.round(canvas.clientWidth * ratio);
  canvas.height = Math.round(canvas.clientHeight * ratio);
  const css = getComputedStyle(document.documentElement);
  colors = ctx.createLinearGradient(0, canvas.height, 0, 0);
  colors.addColorStop(0, '#8370fc');
  colors.addColorStop(0.36, css.getPropertyValue('--accent').trim());
  colors.addColorStop(
    0.65,
    document.documentElement.dataset.omarchyTheme ? css.getPropertyValue('--accent').trim() : '#f193ca',
  );
  colors.addColorStop(1, css.getPropertyValue('--peak').trim());
  draw();
  if (analyzer && !motion.matches) frame = requestAnimationFrame(animate);
}

new ResizeObserver(refresh).observe(canvas);
new IntersectionObserver(([entry]) => {
  visible = entry.isIntersecting;
  refresh();
}).observe(canvas);
motion.addEventListener('change', refresh);
document.addEventListener('visibilitychange', refresh);
document.addEventListener('omarchythemechange', refresh);
