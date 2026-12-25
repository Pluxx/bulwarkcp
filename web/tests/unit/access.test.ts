import { expect, test } from 'vitest';
import { covers } from '#lib/features/settings/access.ts';

test.each([
  ['198.51.100.0/24', '198.51.100.7', true],
  ['198.51.100.0/24', '198.51.101.7', false],
  ['198.51.100.7', '198.51.100.7', true],
  ['198.51.100.7/32', '198.51.100.8', false],
  ['0.0.0.0/0', '198.51.100.7', true],
  ['2001:db8::/32', '2001:db8:1::5', true],
  ['2001:db8::/32', '2001:db9::5', false],
  ['2001:DB8:0:0::1', '2001:db8::1', true],
  ['::/0', '198.51.100.7', false],
  ['300.1.1.1/8', '198.51.100.7', false],
  ['1:2::3::4/1', '2001:db8::1', false],
  ['office/0', '198.51.100.7', false],
])('%s covers %s: %s', (entry, address, expected) => {
  expect(covers(entry, address)).toBe(expected);
});
