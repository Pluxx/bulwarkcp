import { expect, it } from 'vitest';
import { hiddenHeight } from '../../src/lib/keyboard.ts';

it('tells the keyboard from zooming and from address bars', () => {
  expect(hiddenHeight(844, { height: 508, offsetTop: 0, scale: 1 })).toBe(336);
  expect(hiddenHeight(844, { height: 508, offsetTop: 100, scale: 1 })).toBe(236);
  expect(hiddenHeight(844, { height: 422, offsetTop: 0, scale: 2 })).toBe(0);
  expect(hiddenHeight(844, { height: 790, offsetTop: 0, scale: 1 })).toBe(0);
});
