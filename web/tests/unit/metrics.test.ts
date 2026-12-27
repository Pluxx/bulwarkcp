import { expect, test } from 'vitest';
import { alone, appendSample, averageOf, bridged, chartsByGroup, curve, explained, linesOf, spans, splitTitles, summary, type Metric } from '#lib/features/monitoring/series.ts';

const metric = (id: string, title: string, more: Partial<Metric> = {}): Metric => ({ id, title, group: 'disk', unit: 'bytes', kind: 'gauge', enabled: true, default: true, ...more });
const names = { highest: 'max', average: 'avg', lowest: 'min' };

test('charts fill their rows', () => {
  expect(spans([2, 1, 2, 1], 4)).toEqual([[4, 4], [4], [4, 4], [4]]);
  expect(spans([2, 1, 1], 4)).toEqual([[3, 3], [3], [3]]);
  expect(spans([1, 5, 2], 4)).toEqual([[12], [4, 4, 4, 6, 6], [6, 6]]);
  expect(spans([2, 1], 1)).toEqual([[12, 12], [12]]);
  expect(spans([], 3)).toEqual([]);
});

test('the shared words of the titles become the title of the chart', () => {
  expect(splitTitles(['sda read', 'sda write'])).toEqual({ title: 'sda', labels: ['read', 'write'] });
  expect(splitTitles(['used', 'cached'])).toEqual({ title: undefined, labels: ['used', 'cached'] });
  expect(splitTitles(['Load', 'Load'])).toEqual({ title: undefined, labels: ['Load', 'Load'] });
});

test('charts leave out disabled metrics and never mix units', () => {
  const groups = chartsByGroup([metric('a', 'sda read', { chart: 'x' }), metric('b', 'sda write', { chart: 'x' }), metric('c', 'sda busy', { chart: 'x', unit: 'percent' }), metric('d', 'off', { enabled: false, group: 'cpu' })]);
  expect(groups.map((g) => [g.group, g.charts.map((c) => c.metrics.length)])).toEqual([['disk', [2, 1]]]);
});

test('a chart of several metrics has the title of the API, and each line is explained once', () => {
  const both = [metric('a', 'sda: read', { chart: 'x', chart_title: 'sda: read and written', help: 'In.' }), metric('b', 'sda: written', { chart: 'x', chart_title: 'sda: read and written', help: 'Out.' })];
  const chart = (metrics: Metric[]) => chartsByGroup(metrics)[0]!.charts[0]!;
  expect([chart(both).title, chart(both).labels, chart([both[0]!]).title]).toEqual(['sda: read and written', ['read', 'written'], 'sda: read']);
  expect(explained(chart(both))).toEqual([{ name: 'read', help: 'In.' }, { name: 'written', help: 'Out.' }]);
  expect(explained(chart(both.map((one) => ({ ...one, help: 'Same.' }))))).toEqual([{ name: '', help: 'Same.' }]);
});

test('more than four lines become highest, average and lowest', () => {
  const [group] = chartsByGroup(Array.from({ length: 5 }, (_, i) => metric(`m${i}`, `Core ${i}`, { chart: 'core' })));
  const data = { at: [1, 2], series: { m0: [1, null], m1: [2, null], m2: [3, null], m3: [4, null] } };
  expect(linesOf(group!.charts[0]!, data, names)).toEqual([{ label: 'max', values: [4, null] }, { label: 'avg', values: [2.5, null] }, { label: 'min', values: [1, null] }]);
});

test('samples are appended once, old ones leave, new series start with gaps', () => {
  const start = { at: [10, 20, 30], series: { a: [1, 2, 3] } };
  const next = appendSample(start, 40, { a: 4, b: 9 }, 25);
  expect(next).toEqual({ at: [20, 30, 40], series: { a: [2, 3, 4], b: [null, null, 9] } });
  expect(appendSample(next, 30, { a: 5 }, 25)).toBe(next);
});

test('the values of a site join the sample of the server with the same time', () => {
  const server = appendSample({ at: [10], series: { cpu: [1], 'site.shop.memory': [5] } }, 12, { cpu: 2 }, 60);
  const both = appendSample(appendSample(server, 12, { 'site.shop.memory': 6 }, 60), 12, { 'site.blog.memory': 7 }, 60);
  expect(both).toEqual({ at: [10, 12], series: { cpu: [1, 2], 'site.shop.memory': [5, 6], 'site.blog.memory': [null, 7] } });
});

test('a summary ignores gaps', () => {
  expect(summary([null, 2, 4, null])).toEqual({ latest: 4, min: 2, max: 4, average: 3 });
  expect(summary([null])).toBeUndefined();
});

test('a line crosses the holes that restarts leave, but not real ones', () => {
  expect([bridged([]), bridged([0, 60, 120]), bridged([0, 60, 120, 122]), bridged([0, 600, 1200])]).toEqual([300, 300, 300, 2700]);
});

test('a reading that no line reaches gets a point', () => {
  expect(alone([0, 10, 20, 30, 40], [5, null, null, 7, 8], 15)).toEqual([0]);
  expect(alone([0, 10, 20], [null, 3, null], 15)).toEqual([1]);
  expect(alone([0, 10], [null, null], 15)).toEqual([]);
});

test('a curve goes through every value and never beyond them', () => {
  const heights = [10, 10, 2, 20, 18, null, 5, 5, 9];
  const path = curve(heights, 3);
  expect(path.match(/M/g)).toHaveLength(2); // a hole starts a new line
  const pairs = [...path.matchAll(/([\d.-]+) ([\d.-]+)/g)].map(([, x, y]) => [Number(x), Number(y)] as const);
  for (const [i, height] of heights.entries()) if (height !== null) expect(pairs).toContainEqual([i * 3, height]);
  // The control points of each part stay between its ends, so the line between them does, too.
  for (const part of path.split('M').filter(Boolean)) {
    const ys = [...part.matchAll(/[\d.-]+ ([\d.-]+)/g)].map(([, y]) => Number(y));
    for (let i = 0; i + 3 < ys.length; i += 3) for (const y of ys.slice(i + 1, i + 3)) {
      expect(y).toBeGreaterThanOrEqual(Math.min(ys[i]!, ys[i + 3]!));
      expect(y).toBeLessThanOrEqual(Math.max(ys[i]!, ys[i + 3]!));
    }
  }
  expect(curve([], 1)).toBe('');
});

test('the average covers only the last part of a line and skips gaps', () => {
  const data = { at: [0, 600, 1200, 1800, 2400], series: { t: [90, 50, null, 54, 58] } };
  expect(averageOf(data, 't', 1800)).toBe(56); // the reading exactly 30 minutes ago is outside
  expect(averageOf(data, 't', 2400)).toBe(54);
  expect(averageOf(data, 'none', 1800)).toBeNull();
  expect(averageOf({ at: [], series: {} }, 't', 1800)).toBeNull();
});
