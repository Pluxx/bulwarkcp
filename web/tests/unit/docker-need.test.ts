import { expect, it } from 'vitest';
import { memoryNeed } from '../../src/lib/features/docker/need.ts';

it('compares what an app needs with the free memory', () => {
  const GIB = 1024 ** 3;
  const tone = (mb: number, used = 6) => memoryNeed(mb, { total: 16 * GIB, used: used * GIB }).tone;
  expect([1024, 6143, 6144, 9215, 9216, 20480].map((mb) => tone(mb))).toEqual(['ok', 'ok', 'tight', 'tight', 'high', 'high']);
  expect(tone(256, 16)).toBe('high');
  expect(memoryNeed(NaN, { total: GIB, used: 0 }).needed).toBe(0); // the field is empty
});
