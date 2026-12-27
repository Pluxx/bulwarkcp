import type { Schemas } from '#lib/api/types.ts';
import { capitalize } from '#lib/format.ts';

export type Metric = Schemas['Metric'];
export type Columns = { at: number[]; series: Record<string, (number | null)[]> };
export type Line = { label: string; values: (number | null)[] };
export type ChartSpec = { key: string; group: Metric['group']; title: string; unit: Metric['unit']; max: number | undefined; warn: number | undefined; metrics: Metric[]; labels: string[] };

export const GROUPS: Metric['group'][] = ['cpu', 'memory', 'disk', 'network', 'temperature', 'power', 'system', 'services', 'sites', 'stacks'];
/** More lines than this in one chart cannot be told apart. */
export const MAX_LINES = 4;

/** "nvme0n1 read" and "nvme0n1 write" become the title "nvme0n1" with the lines "read" and "write". */
export function splitTitles(titles: string[]): { title: string | undefined; labels: string[] } {
  if (titles.length === 1) return { title: titles[0], labels: ['']};
  const words = titles.map((title) => title.split(' '));
  const shortest = Math.min(...words.map((w) => w.length));
  let shared = 0;
  while (shared < shortest - 1 && words.every((w) => w[shared] === words[0]![shared])) shared++;
  return {
    title: shared ? words[0]!.slice(0, shared).join(' ').replace(/[:,]$/, '') : undefined,
    labels: words.map((w) => w.slice(shared).join(' ')),
  };
}

/** Enabled metrics as charts, in the order of the catalog, by group. Empty groups are left out. */
export function chartsByGroup(catalog: Metric[]): { group: Metric['group']; charts: ChartSpec[] }[] {
  const charts = new Map<string, Metric[]>();
  for (const metric of catalog) {
    if (!metric.enabled) continue;
    // Metrics with different units cannot share an axis.
    const key = `${metric.group}/${metric.chart || metric.id}/${metric.unit}`;
    charts.set(key, [...(charts.get(key) ?? []), metric]);
  }
  const specs = [...charts].map(([key, metrics]): ChartSpec => {
    const { title: shared, labels } = splitTitles(metrics.map((m) => m.title));
    const first = metrics[0]!;
    const fallback = (first.chart ?? first.id).replace(/[._-]+/g, ' ');
    return {
      key, group: first.group, title: (metrics.length > 1 && first.chart_title) || (shared ?? capitalize(fallback)), unit: first.unit, metrics, labels,
      max: metrics.every((m) => m.max === first.max) ? first.max : undefined,
      warn: metrics.every((m) => m.warn === first.warn) ? first.warn : undefined,
    };
  });
  return GROUPS.map((group) => ({ group, charts: specs.filter((spec) => spec.group === group) })).filter(({ charts }) => charts.length);
}

/**
 * Rows without a hole: how many of 12 columns each chart takes, by group. Small groups share a row, one that is larger than
 * a row spreads evenly over its own.
 */
export function spans(groups: readonly number[], columns: number): number[][] {
  const out: number[][] = groups.map(() => []);
  let row: number[] = [];
  const close = () => {
    const charts = row.reduce((sum, i) => sum + groups[i]!, 0);
    for (const i of row) out[i] = Array.from({ length: groups[i]! }, () => 12 / charts);
    row = [];
  };
  groups.forEach((size, i) => {
    if (row.reduce((sum, k) => sum + groups[k]!, size) > columns) close();
    if (size <= columns) return void row.push(i);
    const rows = Math.ceil(size / columns);
    for (let r = 0; r < rows; r++) {
      const charts = Math.floor(size / rows) + (r < size % rows ? 1 : 0);
      out[i]!.push(...Array.from({ length: charts }, () => 12 / charts));
    }
  });
  if (row.length) close();
  return out;
}

/** What the lines of a chart mean. Metrics with the same meaning, such as one per core, are explained once and without a name. */
export function explained({ metrics, labels }: ChartSpec): { name: string; help: string }[] {
  const helps = new Set(metrics.map((metric) => metric.help ?? ''));
  if (helps.size === 1) return [{ name: '', help: [...helps][0]! }].filter(({ help }) => help);
  return metrics.map((metric, i) => ({ name: labels[i] || metric.title, help: metric.help ?? '' })).filter(({ help }) => help);
}

/** One line per metric, or highest, average and lowest when there are too many to tell apart. */
export function linesOf(spec: ChartSpec, data: Columns, names: { highest: string; average: string; lowest: string }): Line[] {
  const all = spec.metrics.map((metric, i) => ({ label: spec.labels[i]!, values: data.series[metric.id] ?? data.at.map(() => null) }));
  if (all.length <= MAX_LINES) return all;
  const highest: Line = { label: names.highest, values: [] };
  const average: Line = { label: names.average, values: [] };
  const lowest: Line = { label: names.lowest, values: [] };
  for (let i = 0; i < data.at.length; i++) {
    const now = all.map((line) => line.values[i]).filter((v): v is number => typeof v === 'number');
    highest.values.push(now.length ? Math.max(...now) : null);
    average.values.push(now.length ? now.reduce((a, b) => a + b, 0) / now.length : null);
    lowest.values.push(now.length ? Math.min(...now) : null);
  }
  return [highest, average, lowest];
}

export const last = (values: readonly (number | null)[] | undefined): number | null => values?.findLast((v) => v !== null) ?? null;

/** Average of the last `seconds` of a line. */
export function averageOf({ at, series }: Columns, id: string, seconds: number): number | null {
  const since = (at.at(-1) ?? 0) - seconds;
  const known = (series[id] ?? []).filter((value, i): value is number => value !== null && at[i]! > since);
  return known.length ? known.reduce((a, b) => a + b, 0) / known.length : null;
}

export function summary(values: readonly (number | null)[]): { latest: number; min: number; average: number; max: number } | undefined {
  const known = values.filter((v): v is number => v !== null);
  if (!known.length) return undefined;
  return { latest: known.at(-1)!, min: Math.min(...known), max: Math.max(...known), average: known.reduce((a, b) => a + b, 0) / known.length };
}

/**
 * Adds a sample and drops what is older than `span` seconds, so an open page never grows. The server sends the values
 * of every site on their own with the time of the sample they belong to: these join the last point.
 */
export function appendSample(data: Columns, at: number, values: Record<string, number>, span: number): Columns {
  const latest = data.at.at(-1) ?? 0;
  if (at < latest) return data;
  if (at === latest) {
    const joined = Object.entries(values).map(([id, value]) => [id, [...(data.series[id]?.slice(0, -1) ?? data.at.slice(1).map(() => null)), value]]);
    return { at: data.at, series: { ...data.series, ...Object.fromEntries(joined) } };
  }
  const start = data.at.findIndex((time) => time > at - span);
  const from = start < 0 ? data.at.length : start;
  const ids = new Set([...Object.keys(data.series), ...Object.keys(values)]);
  const kept = data.at.slice(from);
  return {
    at: [...kept, at],
    series: Object.fromEntries([...ids].map((id) => [id, [...(data.series[id]?.slice(from) ?? kept.map(() => null)), values[id] ?? null]])),
  };
}

/** Rates have no value in the first minute after a restart. Holes up to this long, in seconds or readings, are bridged; a longer one is real. */
const BRIDGED = { seconds: 300, readings: 4.5 };
/** Readings with a hole on both sides: no line reaches them, so they need a point. */
export function alone(at: ArrayLike<number>, values: ArrayLike<number | null | undefined>, hole: number): number[] {
  const known = Array.from({ length: at.length }, (_, i) => i).filter((i) => typeof values[i] === 'number');
  return known.filter((i, k) => !(at[i]! - at[known[k - 1] ?? -1]! <= hole) && !(at[known[k + 1] ?? -1]! - at[i]! <= hole));
}
/** The longest hole that is bridged between readings at these times. */
export function bridged(at: ArrayLike<number>): number {
  const steps = Array.from(at).slice(1).map((time, i) => time - at[i]!).sort((a, b) => a - b);
  return Math.max(BRIDGED.seconds, BRIDGED.readings * (steps[steps.length >> 1] ?? 0));
}

/** An SVG path through heights that are `step` apart: rounded, but never beyond the values (monotone cubic by Fritsch and Carlson). */
export function curve(heights: readonly (number | null)[], step: number): string {
  const rise = (i: number) => (typeof heights[i] === 'number' && typeof heights[i + 1] === 'number' ? (heights[i + 1]! - heights[i]!) / step : undefined);
  const slope = (i: number) => {
    const [before, after] = [rise(i - 1), rise(i)];
    if (before === undefined || after === undefined) return before ?? after ?? 0;
    return before * after <= 0 ? 0 : (2 * before * after) / (before + after);
  };
  const point = (i: number, height: number) => `${(i * step).toFixed(1)} ${height.toFixed(1)}`;
  return heights.map((height, i) => {
    if (height === null) return '';
    const before = heights[i - 1];
    if (typeof before !== 'number') return `M${point(i, height)}`;
    return `C${point(i - 2 / 3, before + (slope(i - 1) * step) / 3)} ${point(i - 1 / 3, height - (slope(i) * step) / 3)} ${point(i, height)}`;
  }).join('');
}
