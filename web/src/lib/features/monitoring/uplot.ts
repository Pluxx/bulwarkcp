import uPlot from 'uplot';
import 'uplot/dist/uPlot.min.css';
import { currentLocale } from '#lib/i18n/index.ts';
import { metric, type MetricUnit } from '#lib/format.ts';
import { alone, bridged } from './series.ts';

export type LineChart = {
  setData(at: number[], lines: (number | null)[][]): void;
  redraw(): void;
  destroy(): void;
};
type Options = {
  lines: number;
  unit: MetricUnit;
  max: number | undefined;
  warn: number | undefined;
  height: number;
  /** Charts with the same key share the crosshair. */
  sync: string;
  onhover: (index: number | null) => void;
};

const cssVar = (name: string) => getComputedStyle(document.documentElement).getPropertyValue(name).trim();
/** Values that never come near zero get an axis that starts below them instead. */
const FLOATING: MetricUnit[] = ['celsius', 'megahertz', 'volts'];
/** Without 2.5, which the short numbers at the axis would round: 0.03, 0.05, 0.08. */
const STEPS = Array.from({ length: 14 }, (_, i) => 10 ** (i - 2)).flatMap((unit) => [1, 2, 5].map((n) => n * unit));
const BINARY_STEPS = Array.from({ length: 5 }, (_, i) => 1024 ** i).flatMap((unit) => [1, 2, 4, 8, 16, 32, 64, 128, 256, 512].map((n) => n * unit));

export function createChart(host: HTMLElement, { lines, unit, max, warn, height, sync, onhover }: Options): LineChart {
  const font = `11.5px ${cssVar('--o-font-sans')}`;
  const color = (i: number) => cssVar(`--mon-${i + 1}`);
  const axis: uPlot.Axis = {
    font, stroke: () => cssVar('--o-subtle'), ticks: { show: false },
    grid: { stroke: () => cssVar('--o-border'), width: 1 },
  };
  const clock = new Intl.DateTimeFormat(currentLocale(), { hour: '2-digit', minute: '2-digit' });
  const day = new Intl.DateTimeFormat(currentLocale(), { day: 'numeric', month: 'short' });

  const chart = new uPlot({
    width: Math.max(host.clientWidth, 120), height, padding: [8, 28, 0, 0], // right: half of the last time
    legend: { show: false },
    cursor: { sync: { key: sync }, drag: { x: false, y: false }, points: { size: 7, fill: (_, i) => color(i - 1), stroke: () => cssVar('--o-surface') } },
    scales: {
      x: { time: true },
      y: {
        range: (_, low, high) => {
          if (low === null || high === null) return [0, max ?? 1];
          if (max !== undefined) return [0, Math.max(max, high)];
          if (FLOATING.includes(unit)) {
            const pad = Math.max((high - low) * 0.2, Math.abs(high) * 0.02, 1);
            return [low - pad, high + pad];
          }
          return [0, high > 0 ? high * 1.15 : 1];
        },
      },
    },
    axes: [
      { ...axis, size: 24, space: 76, grid: { show: false }, values: (u, ticks) => ticks.map((at) => ((u.scales.x!.max! - u.scales.x!.min! > 2 * 86_400 ? day : clock).format(at * 1000))) },
      {
        ...axis, space: 34, gap: 4,
        incrs: unit.startsWith('bytes') ? BINARY_STEPS : STEPS,
        size: (_, labels) => Math.max(34, ...(labels ?? []).map((label) => label.length * 6.5 + 8)),
        values: (_, ticks) => ticks.map((v) => metric(v, unit)),
      },
    ],
    series: [{}, ...Array.from({ length: lines }, (_, i): uPlot.Series => ({
      stroke: () => color(i), width: 1.5,
      paths: uPlot.paths.spline!(), // a curve through all readings that never swings beyond them
      points: { show: false, size: 4, stroke: () => color(i), fill: () => color(i), filter: (u, line) => alone(u.data[0], u.data[line]!, bridged(u.data[0])) },
      gaps: (u, _, __, ___, gaps) => {
        const width = u.valToPos(bridged(u.data[0]), 'x', true) - u.valToPos(0, 'x', true);
        return gaps.filter(([from, to]) => to! - from! > width);
      },
      ...(lines === 1 && { fill: () => `${color(i)}1a` }),
    }))],
    hooks: {
      setCursor: [(u) => onhover(u.cursor.idx ?? null)],
      draw: [(u) => {
        if (warn === undefined || warn > u.scales.y!.max!) return;
        const { ctx, bbox } = u;
        const y = Math.round(u.valToPos(warn, 'y', true)) + 0.5;
        ctx.save();
        ctx.strokeStyle = cssVar('--o-danger');
        ctx.globalAlpha = 0.7;
        ctx.setLineDash([3, 5]);
        ctx.beginPath();
        ctx.moveTo(bbox.left, y);
        ctx.lineTo(bbox.left + bbox.width, y);
        ctx.stroke();
        ctx.restore();
      }],
    },
  }, undefined, host);

  // A finger drags the crosshair sideways; up and down it still scrolls the page.
  chart.over.style.touchAction = 'pan-y';
  chart.over.addEventListener('pointermove', (event) => {
    if (event.pointerType !== 'touch') return;
    const { left, top } = chart.over.getBoundingClientRect();
    chart.setCursor({ left: event.clientX - left, top: event.clientY - top });
  });

  // In the next frame: changing sizes inside the observer makes the browser report a loop.
  let frame = 0;
  const resize = new ResizeObserver(() => {
    cancelAnimationFrame(frame);
    frame = requestAnimationFrame(() => {
      if (host.clientWidth && host.clientWidth !== chart.width) chart.setSize({ width: host.clientWidth, height });
    });
  });
  resize.observe(host);
  return {
    setData: (at, values) => chart.setData([at, ...values] as uPlot.AlignedData),
    redraw: () => chart.redraw(false, true),
    destroy() {
      resize.disconnect();
      cancelAnimationFrame(frame);
      chart.destroy();
    },
  };
}
