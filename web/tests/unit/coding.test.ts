import { expect, it } from 'vitest';
import { nextAwake, type Console } from '#lib/features/coding/queries.ts';

const list = (...awake: boolean[]) => awake.map((on, i) => ({ id: i + 1, awake: on }) as Console);

it('goes round the consoles that are awake', () => {
  const some = list(true, false, true, true);
  expect([nextAwake(some, 1, 1), nextAwake(some, 4, 1), nextAwake(some, 1, -1), nextAwake(some, 4, -1)]).toEqual([3, 1, 4, 3]);
  expect([nextAwake(some, 2, 1), nextAwake(some, 2, -1)]).toEqual([3, 1]); // from one that sleeps
  expect(nextAwake(list(true, false), 1, 1)).toBeUndefined();
});
