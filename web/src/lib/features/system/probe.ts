import type { Schemas } from '#lib/api/types.ts';
import type { ChartSpec, Columns, Metric } from '#lib/features/monitoring/series.ts';

export type Result = Schemas['ProbeResult'];
/** One value of a measurement. For speeds the lowest is the worst. */
export type Value = { id: string; unit: Metric['unit']; read: (result: Result) => number | null; higherIsBetter?: boolean };

/** Unmeasured is null: a download of 0 means that it failed, a latency of 0 that no server answered. */
export const VALUES = {
  read: { id: 'read', unit: 'milliseconds', read: ({ disk }) => disk?.read_ms ?? null },
  write: { id: 'write', unit: 'milliseconds', read: ({ disk }) => disk?.write_ms ?? null },
  slowRead: { id: 'slowRead', unit: 'milliseconds', read: ({ disk }) => disk?.slow_read_ms ?? null },
  slowWrite: { id: 'slowWrite', unit: 'milliseconds', read: ({ disk }) => disk?.slow_write_ms ?? null },
  readSpeed: { id: 'readSpeed', unit: 'bytes_per_second', read: ({ disk }) => disk?.read_speed ?? null, higherIsBetter: true },
  writeSpeed: { id: 'writeSpeed', unit: 'bytes_per_second', read: ({ disk }) => disk?.write_speed ?? null, higherIsBetter: true },
  latency: { id: 'latency', unit: 'milliseconds', read: ({ network }) => network?.latency_ms || null },
  lost: { id: 'lost', unit: 'percent', read: ({ network }) => network?.lost ?? null },
  download: { id: 'download', unit: 'bytes_per_second', read: ({ network }) => network?.download || null, higherIsBetter: true },
  steal: { id: 'steal', unit: 'percent', read: ({ steal }) => steal },
  busy: { id: 'busy', unit: 'percent', read: ({ busy }) => busy },
} satisfies Record<string, Value>;

export const columnsOf = (results: Result[]): Columns => ({
  at: results.map(({ at }) => at),
  series: Object.fromEntries(Object.values(VALUES).map(({ id, read }) => [id, results.map(read)])),
});

export function chartOf(key: string, title: string, help: string, lines: { value: Value; label: string }[]): ChartSpec {
  const { unit } = lines[0]!.value;
  const max = unit === 'percent' ? 100 : undefined;
  return {
    key, group: 'disk', title, unit, max, warn: undefined, labels: lines.length > 1 ? lines.map(({ label }) => label) : [''],
    metrics: lines.map(({ value, label }) => ({ id: value.id, group: 'disk', title: label, unit, kind: 'gauge', enabled: true, default: true, help })),
  };
}

const median = (values: number[]) => values.sort((a, b) => a - b)[Math.floor((values.length - 1) / 2)]!;
/** So many measurements at an hour make a pattern, and it has to be this much worse than usual. */
const PATTERN = { days: 2, worse: 1.3 };

export type Findings = { usual: number; worst: number; worstAt: number; /** Hour of the day in the time zone of the browser. */ slowHour?: number };
export function findings(results: Result[], { read, higherIsBetter = false }: Value): Findings | undefined {
  const known = results.flatMap((result) => {
    const value = read(result);
    return value === null ? [] : [{ value, at: result.at }];
  });
  if (!known.length) return undefined;
  const worse = (a: number, b: number) => (higherIsBetter ? a < b : a > b);
  const worst = known.reduce((a, b) => (worse(b.value, a.value) ? b : a));
  const usual = median(known.map(({ value }) => value));
  const hours = new Map<number, number[]>();
  for (const { value, at } of known) {
    const hour = new Date(at * 1000).getHours();
    hours.set(hour, [...(hours.get(hour) ?? []), value]);
  }
  const typical = [...hours].filter(([, values]) => values.length >= PATTERN.days).map(([hour, values]) => ({ hour, value: median(values) }));
  const slow = hours.size > 1 && typical.length ? typical.reduce((a, b) => (worse(b.value, a.value) ? b : a)) : undefined;
  const clear = slow && (higherIsBetter ? slow.value * PATTERN.worse <= usual : slow.value >= usual * PATTERN.worse && slow.value > 0);
  return { usual, worst: worst.value, worstAt: worst.at, ...(clear && { slowHour: slow.hour }) };
}
