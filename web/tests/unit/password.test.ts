import { expect, test } from 'vitest';
import { allowedPassword } from '#lib/features/auth/password.ts';

test('a password needs twelve characters and all four kinds', () => {
  for (const good of ['Maple-harbor4', 'Ünïcode-Wort-7', 'Harbor$Maple9']) expect(allowedPassword(good), good).toBe(true);
  for (const bad of ['Short-1a', 'maple-harbor4', 'MAPLE-HARBOR4', 'Maple-harbors', 'MapleHarbor44', 'Maple harbor 4']) expect(allowedPassword(bad), bad).toBe(false);
});
