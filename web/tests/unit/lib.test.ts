import { afterEach, describe, expect, test } from 'vitest';
import { bytes, duration, metric, serverMonth } from '#lib/format.ts';
import { lastErrors } from '#lib/ui/log.ts';
import { localPath, redirectFor } from '#lib/guard.ts';
import { addTranslation, messages, setLocale } from '#lib/i18n/index.ts';
import { filterRows, sortRows, visibleRange } from '#lib/ui/rows.ts';
import { cleanDomain, isDomain, newDraft, splitCommand, suggestName, toRequest } from '#lib/features/sites/draft.ts';

describe('guard', () => {
  test.each([
    ['setup', '/', '/setup'], ['anonymous', '/', '/login'], ['anonymous', '/setup', undefined], ['anonymous', '/login', undefined],
    ['anonymous', '/sites/3', '/login?next=%2Fsites%2F3%3Ftab%3Dlogs'], ['second_factor', '/enroll', '/login'], ['enroll', '/login', '/enroll'],
    ['full', '/sites', undefined], ['full', '/login', '/'],
  ] as const)('%s at %s goes to %s', (state, path, target) => {
    expect(redirectFor(state, path, path === '/sites/3' ? '?tab=logs' : '')).toBe(target);
  });
  test.each(['//evil.example', '/\\evil.example', '/\t/evil.example', '/\n\\evil.example', '/sites\u0085', 'https://evil.example', 'javascript:alert(1)', null])('%s is not a local path', (next) => {
    expect(localPath(next)).toBe('/');
  });
  test('continues where the person wanted to go', () => expect(redirectFor('full', '/login', '', '/sites?x=1')).toBe('/sites?x=1'));
});

describe('messages', () => {
  afterEach(() => setLocale('en'));
  const t = messages('test', { hello: 'Hello {name}', sites: 'one site|{count} sites', plain: 'Plain' });
  test('fills in, counts and formats', () => {
    expect([t('hello', { name: '{count}' }), t('sites', { count: 1 }), t('sites', { count: 1200 })]).toEqual(['Hello {count}', 'one site', '1,200 sites']);
  });
  test('uses a translation and falls back to English', () => {
    setLocale('pl');
    addTranslation('test', { sites: '{count} strona|{count} strony|{count} stron' });
    expect([t('sites', { count: 1 }), t('sites', { count: 3 }), t('sites', { count: 5 }), t('plain')]).toEqual(['1 strona', '3 strony', '5 stron', 'Plain']);
  });
});

test('units', () => {
  expect(bytes(0)).toBe('0 B');
  expect(bytes(1536)).toMatch(/^1\.5\s?KiB$/);
  expect(metric(52.4, 'celsius')).toMatch(/°C$/);
  expect(metric(2 * 1024 ** 2, 'bytes_per_second')).toMatch(/MiB\/s$/);
  expect(duration(0)).not.toBe('');
});

describe('rows', () => {
  const rows = [{ n: 'site10', v: 2 }, { n: 'Site2', v: null }, { n: 'site1', v: 30 }];
  test('sorts numbers in text by value and keeps empty values last', () => {
    expect(sortRows(rows, (r) => r.n, false).map((r) => r.n)).toEqual(['site1', 'Site2', 'site10']);
    expect(sortRows(rows, (r) => r.v, true).map((r) => r.v)).toEqual([30, 2, null]);
    expect(sortRows(rows, (r) => r.v, false).map((r) => r.v)).toEqual([2, 30, null]);
  });
  test('filters by every word', () => expect(filterRows(rows, (r) => [r.n, r.v], '30 SITE')).toEqual([rows[2]]));
  test('draws only what is visible', () => {
    expect(visibleRange(0, 300, 30, 1000)).toEqual({ from: 0, to: 18 });
    expect(visibleRange(1e9, 300, 30, 1000).to).toBe(1000);
  });
});

describe('new site', () => {
  test.each([['https://Example.com/shop?x=1', 'example.com'], [' example.com. ', 'example.com']])('%s is cleaned', (input, domain) => expect(cleanDomain(input)).toBe(domain));
  test.each([['example.com', true], ['*.example.com', true], ['müller.de', true], ['example', false], ['203.0.113.9', false], ['-a.com', false], ['a b.com', false], ['', false]])('%s: %s', (domain, valid) => expect(isDomain(domain)).toBe(valid));
  test.each([
    ['www.example.com', [], 'example'], ['my-shop.example.com', [], 'myshop'], ['*.example.com', [], 'example'], ['24.example.com', [], 'example'], ['example.com', ['example', 'example2'], 'example3'],
    ['3d-print.de', [], 'dprint'], [`${'a'.repeat(40)}.de`, ['a'.repeat(24)], `${'a'.repeat(23)}2`], ['', [], ''],
  ])('%s suggests a valid user name', (domain, taken, name) => expect(suggestName(domain, taken)).toBe(name));
  test('splits a command without a shell', () => {
    expect(splitCommand(`node  "my server.js" --title='a "b"' "" $HOME`)).toEqual(['node', 'my server.js', '--title=a "b"', '', '$HOME']);
  });
  test('WordPress is a PHP site with its database', () => {
    const request = toRequest({ ...newDraft(), kind: 'wordpress', domain: 'blog.de', name: 'blog', php: '8.4', command: 'left over', port: 3000, setup: { title: 'Blog', admin_user: 'dana', admin_email: 'dana@example.com', admin_password: 'correct horse' } });
    expect(request).toMatchObject({ app: 'wordpress', database: 'mariadb', wordpress: { title: 'Blog', admin_user: 'dana' }, config: { kind: 'php', redirect_domains: ['www.blog.de'], command: [], port: 0 } });
  });
  test('apps bring their kind, folder and database', () => {
    const base = { ...newDraft(), domain: 'shop.de', name: 'shop', php: '8.4', docroot: 'left/over', setup: { title: 'Shop', admin_user: 'dana', admin_email: 'dana@example.com', admin_password: 'Correct-horse-1' } };
    expect(toRequest({ ...base, kind: 'drupal' })).toMatchObject({ app: 'drupal', database: 'mariadb', setup: { admin_user: 'dana' }, config: { kind: 'php', docroot: 'web', php_version: '8.4', front_controller: true } });
    const symfony = toRequest({ ...base, kind: 'symfony', database: 'postgresql', webapp: false });
    expect(symfony).toMatchObject({ app: 'symfony', database: 'postgresql', setup: { webapp: false } });
    const astro = toRequest({ ...base, kind: 'astro' });
    expect(astro).toMatchObject({ app: 'astro', setup: {}, config: { kind: 'static', docroot: 'dist', php_version: '' } });
    expect(JSON.stringify([symfony, astro]), 'a password typed for another app stays here').not.toContain('Correct');
    expect(astro).not.toHaveProperty('database');
  });
  test('a wildcard comes without a certificate, a proxy without limits', () => {
    expect(toRequest({ ...newDraft(), domain: '*.blog.de' })).toMatchObject({ certificate: false, config: { limits: { memory_mb: 512 } } });
    expect(toRequest({ ...newDraft(), kind: 'proxy', domain: 'blog.de', port: 8080 })).toMatchObject({ certificate: true, config: { port: 8080, limits: { memory_mb: 0 } } });
  });
  test('an app keeps its command and port, a subdomain gets no www', () => {
    const request = toRequest({ ...newDraft(), kind: 'app', domain: 'api.blog.de', name: 'api', command: 'node server.js', port: 4000 });
    expect(request.config).toMatchObject({ kind: 'app', command: ['node', 'server.js'], port: 4000, php_version: '', redirect_domains: [] });
    expect(request).not.toHaveProperty('database');
  });
});

test('to explain: the last errors of a log, or its end', () => {
  expect(lastErrors(['ok', '\u001b[31mfatal: a\u001b[0m', '"GET / HTTP/2.0" 502 12', '"GET /404 HTTP/2.0" 200 5', 'Failed b'])).toBe('fatal: a\n"GET / HTTP/2.0" 502 12\nFailed b');
  expect(lastErrors(['a', 'b', 'c'], 2)).toBe('b\nc');
});

test('a month of the server has its own name in every browser', () => {
  for (const zone of ['-10:00', '-05:00', '+00:00', '+01:00', '+05:30', '+13:00']) {
    expect(serverMonth(Date.parse(`2027-01-01T00:00:00${zone}`) / 1000)).toMatchObject({ name: 'January 2027', day: 1 });
  }
});
