import { describe, expect, test } from 'vitest';
import type { Schemas } from '../../src/lib/api/types.ts';
import { isFiltered, logAddress, readFilter, toQuery } from '../../src/lib/features/sites/logFilter.ts';
import { packageRows, sortExtensions } from '../../src/lib/features/sites/packages/packages.ts';
import { newPreviews, previewProblems, withPreviews } from '../../src/lib/features/sites/previews.ts';
import { domainRows } from '../../src/lib/features/sites/settings/domains.ts';
import { fieldInDraft, isPagePath, problemsOf, toConfig, toDraft, workerFrom } from '../../src/lib/features/sites/settings/form.ts';
import { siteConfig } from '../../mock/world.ts';

describe('filters of a log', () => {
  const read = (query: string, log = 'access') => readFilter(new URLSearchParams(query), log);
  test('the address keeps them, and only visits have a status', () => {
    const address = '?log=access&search=%2Fcart&status=4xx&hours=24';
    expect(logAddress('access', read(address))).toBe(address);
    expect(logAddress('error', read(address))).toBe('?log=error&search=%2Fcart&hours=24');
    expect(logAddress('access', read('from=100&to=200'))).toBe('?log=access&from=100&to=200');
  });
  test('nonsense in the address is ignored', () => {
    expect(read('status=200&hours=5&from=x&to=-1&search=%20')).toEqual({ search: '', from: 0, to: 0 });
    expect([isFiltered(read('')), isFiltered(read('to=5'))]).toEqual([false, true]);
  });
  test('hours count back from now', () => {
    expect(toQuery(read('hours=1&from=5'), 10_000.7)).toEqual({ from: 6400 });
    expect(toQuery(read('search=a&to=9'), 10_000)).toEqual({ search: 'a', to: 9 });
  });
});

describe('error pages, workers and protected paths', () => {
  const config = siteConfig('shop.example.com');
  const wrong = (change: Partial<ReturnType<typeof toDraft>>, users = ['editor']) => Object.entries(problemsOf({ ...toDraft(config), ...change }, users)).filter(([, text]) => text).map(([field]) => field);
  const queue = { name: 'queue', command: "php artisan queue:work 'a b'", count: 1, memory_mb: 32, max_hours: 0 };

  test('empty rows are not sent, and the rest survives the form', () => {
    const full = { ...config, protected_paths: ['/admin'], error_pages: [{ code: 404 as const, path: '/404.html' }], workers: [{ name: 'queue', command: ['php', 'a b'], count: 2, memory_mb: 128, max_hours: 1 }] };
    expect(toConfig(toDraft(full), [])).toEqual(full);
    expect(toConfig({ ...toDraft(config), protected_paths: ' \n', error_pages: [{ code: 404, path: ' ' }], workers: [workerFrom('own', [])] }, [])).toEqual(config);
  });
  test('names the field with a problem', () => {
    expect(wrong({ protected_paths: 'admin' })).toEqual(['protected_paths']);
    expect([wrong({ protected_paths: '/admin' }, []), wrong({ protected_paths: '/admin' })]).toEqual([['protected_paths'], []]);
    expect(['/404.html', '/errors/404.htm', '/404.php', '/.well/404.html', '/a b.html'].map((path) => wrong({ error_pages: [{ code: 404, path }] }).length)).toEqual([0, 0, 1, 1, 1]);
    const { memory_mb } = config.limits;
    expect([wrong({ workers: [{ ...queue, memory_mb }] }), wrong({ workers: [{ ...queue, memory_mb }, { ...queue, name: 'two' }] })]).toEqual([[], ['workers']]);
    expect(wrong({ error_pages: [{ code: 404, path: '/a.html' }, { code: 404, path: 'b.html' }] })).toEqual(['error_pages.1.path', 'error_pages.1.code']);
    expect(wrong({ workers: [queue, { ...queue, count: 11 }, { ...queue, name: 'My queue', command: '' }] })).toEqual(['workers.1.name', 'workers.1.count', 'workers.2.name', 'workers.2.command']);
    expect(wrong({ kind: 'proxy', docroot: '', error_pages: [{ code: 404, path: 'x' }], workers: [{ ...queue, command: '' }] }).filter((field) => /error_pages|workers/.test(field))).toEqual([]);
  });
  test('the server counts without the empty rows', () => {
    const draft = { redirects: [], error_pages: [{ code: 404 as const, path: '' }, { code: 500 as const, path: '/x' }], workers: [workerFrom('own', []), queue] };
    expect(['error_pages.0.path', 'workers.0.name', 'workers.0.command.1', 'workers'].map((field) => fieldInDraft(draft, field))).toEqual(['error_pages.1.path', 'workers.1.name', 'workers.1.command.1', 'workers']);
  });
  test('a preset gets a free name', () => {
    const first = workerFrom('symfony', []);
    expect([first.name, workerFrom('typo3', [first]).name, workerFrom('own', [workerFrom('own', [])]).name]).toEqual(['messenger', 'messenger2', '']);
  });
});

test('previews: checked by field, and the rest of the settings is kept', () => {
  const previews = newPreviews('www.shop.example.com');
  expect(previews.domain).toBe('preview.shop.example.com');
  const fields = (change: object) => Object.entries(previewProblems({ ...previews, ...change })).filter(([, text]) => text).map(([field]) => field);
  expect([fields({}), fields({ domain: '*.example.com', keep_days: null, max: 21 })]).toEqual([[], ['previews.domain', 'previews.keep_days', 'previews.max']]);
  const git = { repository: 'r', ref: 'main', build: ['npm-ci'], shared: ['.env'], keep: 5, check_path: '', webhook_url: 'x' } as unknown as Schemas['GitDeploy'];
  expect(withPreviews(git, previews)).toEqual({ repository: 'r', ref: 'main', build: ['npm-ci'], shared: ['.env'], keep: 5, check_path: '', previews });
});

test('a domain is told what to do only where something is wrong', () => {
  const report: Schemas['DomainReport'] = { domain: 'a.org', addresses: ['203.0.113.10'], points_here: true, certificate: 'valid', mail: [{ kind: 'spf', state: 'ok', found: 'v=spf1 -all', hint: '' }, { kind: 'dmarc', state: 'missing', found: '', hint: 'no_dmarc' }] };
  expect(domainRows(report).map(({ state, hint }) => [state, hint !== ''])).toEqual([['ok', false], ['ok', false], ['ok', false], ['missing', true]]);
  expect(domainRows(report).at(-1)!.hint).toContain('_dmarc.a.org');
  expect(domainRows({ ...report, points_here: false, addresses: [], certificate: 'none', mail: [] }).map(({ state }) => state)).toEqual(['missing', 'missing']);
});

describe('packages', () => {
  const hole = (name: string, version: string) => ({ package: name, version, fixed_in: '', title: 'x', cve: '', link: '', severity: 'high' as const });
  test('known holes stand beside the versions, unless the version is gone', () => {
    const rows = packageRows([{ name: 'a/a', current: '1.0', newest: '1.0', latest: '2.0' }, { name: 'b/b', current: 'v1.1', newest: 'v1.2', latest: 'v1.2' }], [hole('b/b', '1.1'), hole('a/a', '0.9'), hole('c/c', '3.0')]);
    expect(rows.map(({ name, update, holes }) => [name, update, holes.length])).toEqual([['b/b', 'v1.2', 1], ['c/c', '', 1], ['a/a', '', 0]]);
  });
  test('extensions with holes come first, then updates', () => {
    const one = (name: string, holes: number, update = '') => ({ kind: 'plugin' as const, slug: name, name, version: '1', active: true, update, holes });
    expect(sortExtensions([one('a', 0), one('b', 0, '2'), one('c', 1)]).map(({ name }) => name)).toEqual(['c', 'b', 'a']);
  });
});

test('the page that is checked may have a query, but no other host', () => {
  expect(['/', '/en/start?x=1', '', 'status', '//other.org', '/a b', '/a#b', '/\\other.org'].map(isPagePath)).toEqual([true, true, false, false, false, false, false, false]);
});
