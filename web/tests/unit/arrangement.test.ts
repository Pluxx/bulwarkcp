import { expect, test } from 'vitest';
import type { Schemas } from '#lib/api/types.ts';
import { BLOCKS, complete, isHalf, move } from '#lib/features/overview/arrangement.svelte.ts';
import { newDraft, toRequest } from '#lib/features/sites/draft.ts';
import { withTemplate } from '#lib/features/sites/template.ts';

const order = (blocks: { block: string }[]) => blocks.map(({ block }) => block);

test('whatever is stored, every block of the overview is there once', () => {
  expect(order(complete('nonsense'))).toEqual([...BLOCKS]);
  const some = complete([{ block: 'jobs', shown: false }, { block: 'gone' }, null, { block: 'jobs' }]);
  expect(order(some)).toEqual(['jobs', 'numbers', 'hardware', 'server', 'software']);
  expect(some.map(({ shown }) => shown)).toEqual([false, true, true, true, true]);
});

test('a block moves past those that the person does not get', () => {
  const among = ['numbers', 'jobs'] as const;
  expect(order(move(complete([]), 'jobs', -1, among))).toEqual(['jobs', 'hardware', 'server', 'numbers', 'software']);
  expect(order(move(complete([]), 'numbers', -1, among))).toEqual([...BLOCKS]);
});

test('jobs and software share a row only side by side', () => {
  expect(isHalf(['jobs', 'software'], 0)).toBe(true);
  expect(isHalf(['jobs', 'server', 'software'], 2)).toBe(false);
  expect(isHalf(['server', 'jobs'], 0)).toBe(false);
});

test('a new site takes over settings, but nothing that belongs to the other site', () => {
  const { config } = toRequest({ ...newDraft(), domain: 'new.example' });
  const like: Schemas['SiteConfig'] = {
    ...config, domains: ['old.example'], docroot: 'web', redis_mb: 64, rate_limit_rps: 5, php: { ...config.php, memory_mb: 512 }, maintenance: true, hsts: true, snippet: 'x', allow_ips: ['203.0.113.1'], basic_auth_users: ['ann'],
    redirects: [{ from: '/a', to: '/b', code: 301 }] as Schemas['Redirect'][],
  };
  expect(withTemplate(config, like)).toEqual({ ...config, redis_mb: 64, rate_limit_rps: 5, php: like.php });
  expect(withTemplate(config, { ...like, kind: 'static' })).toBe(config);
  expect(withTemplate(config, undefined)).toBe(config);
});
