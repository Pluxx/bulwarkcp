import { expect, test } from 'vitest';
import { serverText, translateAnswer } from '#lib/i18n/sentences.ts';
import { maskEmails } from '#lib/mask.ts';

test('email addresses are recognizable but not readable', () => {
  expect(maskEmails('arcatraz@example.com')).toBe('ar***z@e***e.com');
  expect(['ab@x.de', 'a@b.co.uk', 'max.müller+x@mail.example.org'].map(maskEmails)).toEqual(['a***@x***.de', 'a***@b***o.uk', 'ma***x@m***e.org']);
  expect(maskEmails('Two: <ann.lee@example.com>, "bob.b@example.net".')).toBe('Two: <an***e@e***e.com>, "bo***b@e***e.net".');
  for (const other of ['git@github.com:a/b.git', 'php@8.4.service', '@scope/package@1.2.3', 'https://example.com/@me', 'user@host']) expect(maskEmails(other)).toBe(other);
});
test('a hostile line does not hold up the browser', () => {
  const start = performance.now();
  maskEmails(`@${'a.'.repeat(200_000)}${'a@'.repeat(50_000)}`);
  expect(performance.now() - start).toBeLessThan(1000);
});
test('answers hide addresses in what is only shown, also in English', () => {
  expect(translateAnswer({ actor: 'owner@example.com (token x)', detail: { by: 1 }, user: { email: 'owner@example.com' }, hits: [{ href: '/users', title: 'A', detail: 'dev@example.com' }] }))
    .toEqual({ actor: 'ow***r@e***e.com (token x)', detail: { by: 1 }, user: { email: 'owner@example.com' }, hits: [{ href: '/users', title: 'A', detail: 'd***@e***e.com' }] });
  expect(translateAnswer({ buttons: [{ label: 'Ban', args: { target: 'steve@survival.example' } }] })).toEqual({ buttons: [{ label: 'Ban', args: { target: 'steve@survival.example' } }] });
  expect(serverText('Somebody guesses the sign-in codes of owner@example.com')).not.toContain('owner@');
});
