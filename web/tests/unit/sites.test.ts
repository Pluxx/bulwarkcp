import { describe, expect, test } from 'vitest';
import { failedDeploy, isRepository, offeredSteps, releaseTime, toggleStep } from '../../src/lib/features/sites/builds.ts';
import { diffLines, foldDiff } from '../../src/lib/features/sites/diff.ts';
import { joinCommand, splitCommand } from '../../src/lib/features/sites/draft.ts';
import { parseEnv } from '../../src/lib/features/sites/envLines.ts';
import { cleanFolder, editable, join, languageOf, originOf, parentOf, parseMatch, ROOT, trailOf, viewable } from '../../src/lib/features/sites/files/paths.ts';
import { flip, letters, presetOf, tooOpen } from '../../src/lib/features/sites/files/permissions.ts';
import { firstSite } from '../../src/lib/features/sites/central/last.ts';
import { fillSteps } from '../../src/lib/features/sites/traffic/requests.ts';
import { chartsOf } from '../../src/lib/features/sites/metrics.ts';
import { describeCalendar, fromCalendar, toCalendar, unixTime } from '../../src/lib/features/sites/schedule.ts';
import { fillSuggested, isChanged, isSuggested, problemsOf, sameConfig, switchPageCache, toConfig, toDraft, useRuntime } from '../../src/lib/features/sites/settings/form.ts';
import { tlsState, uncovered, type Site } from '../../src/lib/features/sites/site.ts';
import { appProblems, missingFor, phpFor, type System } from '../../src/lib/features/sites/apps.ts';
import { newSetup, setupProblems } from '../../src/lib/features/sites/wordpress.ts';
import { newPassword } from '../../src/lib/password.ts';
import { newCatalog } from '../../mock/metrics.ts';
import { siteConfig } from '../../mock/world.ts';

describe('requests', () => {
  const point = (at: number, requests: number) => ({ at, requests, bytes: requests * 10, s2xx: requests, s3xx: 0, s4xx: 0, s5xx: 0, avg_ms: 40 });
  test('a step without requests counts 0 and has no answer time', () => {
    const { at, series } = fillSteps({ since: 300, until: 1200, step: 300, points: [point(300, 2), point(900, 4)] });
    expect([at, series.s2xx, series.bytes, series.avg_ms]).toEqual([[300, 600, 900], [2, 0, 4], [20, 0, 40], [40, null, 40]]);
  });
  test('the step that still runs is left out, unless it is all there is', () => {
    expect(fillSteps({ since: 0, until: 700, step: 300, points: [point(0, 1), point(600, 1)] }).at).toEqual([0, 300]);
    expect(fillSteps({ since: 0, until: 700, step: 300, points: [point(600, 1)] }).series.s2xx).toEqual([0, 0, 1]);
    expect(fillSteps({ since: 300, until: 300, step: 300, points: [] }).at).toEqual([]);
  });
});

describe('files', () => {
  test('the last site comes first while it is still there', () => {
    expect([firstSite([{ id: 1 }, { id: 2 }], 2), firstSite([{ id: 1 }], 2), firstSite([], 2)]).toEqual([{ id: 2 }, { id: 1 }, undefined]);
  });
  test('only small images of known kinds are shown, never SVG', () => {
    const entry = (name: string, size = 10) => viewable({ name, size, dir: false, link: false, mode: '0644', modified: 0 });
    expect([entry('a.PNG'), entry('a.webp'), entry('a.svg'), entry('a.png.php'), entry('a.jpg', 6 * 1024 ** 2)]).toEqual([true, true, false, false, false]);
  });
  test('paths start at the folder of the site', () => {
    expect([join(ROOT, 'a'), join('a', 'b'), parentOf('a/b'), parentOf('a')]).toEqual(['a', 'a/b', 'a', ROOT]);
    expect(trailOf('a/b')).toEqual([{ name: 'a', path: 'a' }, { name: 'b', path: 'a/b' }]);
    expect(['', '/public/', 'a/../..', './x'].map(cleanFolder)).toEqual([ROOT, 'public', undefined, 'x']);
  });
  test('only files of the site in an unpacked backup have a place to go back to', () => {
    expect(['.restore-4f2a91c0/app/public/a.css', '.restore-4f2a91c0/app', '.restore-4f2a91c0/backups/x.sql', 'public/.restore-4f2a91c0/app/a'].map(originOf)).toEqual(['public/a.css', undefined, undefined, undefined]);
  });
  test('a failed deploy counts until the next one', () => {
    const job = (kind: string, state: string) => ({ kind, state }) as never;
    expect(failedDeploy([job('backup.run', 'done'), job('site.deploy', 'failed'), job('site.deploy', 'done')])).toBeDefined();
    expect(failedDeploy([job('site.deploy', 'running'), job('site.deploy', 'failed')])).toBeUndefined();
  });
  test('editor opens text only and knows the language', () => {
    const file = { name: 'a.php', dir: false, link: false, size: 10, mode: '0644', modified: 0 };
    expect([file, { ...file, name: 'a.JPG' }, { ...file, size: 3e6 }].map(editable)).toEqual([true, false, false]);
    expect(['x/.env.local', 'a.php', 'Dockerfile', 'LICENSE'].map(languageOf)).toEqual(['env', 'php', 'dockerfile', 'text']);
  });
  test('search results keep colons in the text', () => {
    expect(parseMatch('src/a.php:12:  $x = "a:1:b";')).toEqual({ path: 'src/a.php', line: 12, text: '$x = "a:1:b";' });
    expect(parseMatch('strange')).toEqual({ path: 'strange', line: 0, text: '' });
  });
  test('permissions in words', () => {
    expect([presetOf('0644', false), presetOf('0755', true), presetOf('0640', false)]).toEqual(['normal', 'normal', undefined]);
    expect([letters('0754'), flip('644', 2, 2), tooOpen('0666'), tooOpen('0644')]).toEqual(['rwxr-xr--', '646', true, false]);
  });
});

describe('diff', () => {
  const text = (before: string, after: string) => diffLines(before, after).map(({ sign, text: line }) => sign + line);
  test('keeps what is the same', () => {
    expect(text('a\nb\nc\n', 'a\nx\nc\n')).toEqual([' a', '-b', '+x', ' c']);
    expect(text('', 'a\n')).toEqual(['+a']);
    expect(text('a\nb\nc\nd', 'b\nd\ne')).toEqual(['-a', ' b', '-c', ' d', '+e']);
  });
  test('folds long unchanged parts', () => {
    const lines = Array.from({ length: 20 }, (_, i) => `l${i}`);
    const parts = foldDiff(diffLines(lines.join('\n'), lines.with(10, 'new').join('\n')));
    expect(parts[0]).toEqual({ skipped: 7 });
    expect(parts.at(-1)).toEqual({ skipped: 6 });
    expect(parts).toHaveLength(10);
  });
});

describe('schedule', () => {
  test.each(['*:*', '*:0/5', '*:07', '*-*-* 03:30:00', 'Tue *-*-* 08:00:00', '*-*-01 04:00:00', 'Mon..Fri *-*-* 09:00'])('%s survives the form', (text) => expect(toCalendar(fromCalendar(text))).toBe(text));
  test('says it in words', () => {
    expect(['*:0/5', 'daily', 'Sun *-*-* 01:05:00', 'Mon,Tue *-*-* 01:00'].map(describeCalendar)).toEqual(['Every 5 minutes', 'Every day at 00:00', 'Every Sunday at 01:05', 'Mon,Tue *-*-* 01:00']);
    expect([unixTime('2026-12-24T00:00:00Z'), unixTime(''), unixTime('n/a')]).toEqual([1_798_070_400, 0, 0]);
  });
});

describe('git deploy', () => {
  test('steps keep a sensible order', () => {
    expect(toggleStep(['npm-build', 'own-step'], 'composer-install')).toEqual(['own-step', 'composer-install', 'npm-build']);
    expect(toggleStep(['composer-install', 'npm-ci'], 'npm-ci')).toEqual(['composer-install']);
  });
  test('repositories and releases', () => {
    expect(['git@github.com:a/b.git', 'https://example.com/a', 'ssh://git@host/a', 'file:///etc', 'a/b', '--upload-pack=x'].map(isRepository)).toEqual([true, true, true, false, false, false]);
    expect([releaseTime('20261224000000'), releaseTime('x')]).toEqual([1_798_070_400, 0]);
  });
});

describe('site', () => {
  test('certificate states and names it does not cover', () => {
    const at = (not_after: number, state = 'valid', renew_at = 0) => tlsState({ certificate: { not_after, state, renew_at } } as Site, 1e6);
    expect([at(0, 'issuing'), at(0, 'failed'), at(9e5), at(1e6 + 2e6), at(1e6 + 5e5)]).toEqual(['pending', 'failed', 'expired', 'valid', 'expiring']);
    expect(uncovered(['a.org', 'www.a.org', 'x.y.a.org'], ['a.org', '*.a.org'])).toEqual(['x.y.a.org']);
  });
  test('charts of a site drop its name', () => {
    expect(chartsOf('shop', newCatalog().map((metric) => ({ ...metric, enabled: metric.id.startsWith('site.') }))).map(({ title, labels }) => [title, labels])).toEqual([['Memory', ['']], ['Processor', ['']], ['Disk traffic', ['Read', 'Write']]]);
    expect(chartsOf('shop', newCatalog())).toEqual([]);
  });
  test('commands survive splitting and joining', () => {
    const words = ['node', 'a b', "it's", '', '"x"'];
    expect(splitCommand(joinCommand(words))).toEqual(words);
  });
});

describe('settings', () => {
  const config = siteConfig('shop.example.com', { basic_auth_users: ['kim'], allow_ips: ['203.0.113.0/24'] });
  const wrong = (change: Partial<ReturnType<typeof toDraft>>) => Object.entries(problemsOf({ ...toDraft(config), ...change })).filter(([, text]) => text).map(([field]) => field);

  test('the form changes nothing by itself', () => {
    expect(toConfig(toDraft(config), config.basic_auth_users)).toEqual(config);
    expect(isChanged(toDraft(config), config)).toBe(false);
    expect(sameConfig(config, { ...config, basic_auth_users: [] })).toBe(true);
    expect(isChanged({ ...toDraft(config), domains: 'shop.example.com\nnew.example.com' }, config)).toBe(true);
  });
  test('a limit for sign-ins stays undecided until somebody chooses one', () => {
    const { login_limit: _, login_paths: __, ...old } = config;
    expect(toConfig(toDraft(old), config.basic_auth_users)).toEqual(old);
    expect(toConfig({ ...toDraft(old), login_limit: 0 }, [])).toMatchObject({ login_limit: 0, login_paths: [] });
    expect(toConfig({ ...toDraft(old), login_paths: '/login\n' }, [])).toMatchObject({ login_limit: 0, login_paths: ['/login'] });
    expect(wrong({ login_limit: 5, login_paths: '' })).toEqual(['login_paths']);
    expect(wrong({ login_paths: 'login' })).toEqual(['login_paths']);
  });
  test('names the field with a problem', () => {
    expect(wrong({})).toEqual([]);
    expect(wrong({ domains: 'nonsense' })).toEqual(['domains']);
    expect(wrong({ domains: 'a.org', redirect_domains: 'a.org' })).toEqual(['domains']);
    expect(wrong({ allow_ips: '1.2.3.4\n::1/128\n300.1.1.1' })).toEqual(['allow_ips']);
    expect(wrong({ deny_ips: '1.2.3.4/33' })).toEqual(['deny_ips']);
    expect(wrong({ limits: { ...config.limits, memory_mb: 1 } })).toEqual(['limits.memory_mb']);
    expect(wrong({ redirects: [{ from: 'old', to: '//evil.example', code: 301 }, { from: '', to: '', code: 301 }] })).toEqual(['redirects.0.from', 'redirects.0.to']);
    expect(wrong({ lock_code: true, writable_paths: '../x' })).toEqual(['writable_paths']);
  });
  test('options for speed are off until somebody switches them on', () => {
    expect(toConfig(toDraft({ ...config, performance: 'save_memory' }), config.basic_auth_users)).toEqual(config);
    expect(switchPageCache(false, config)).toBeUndefined();
    const page_cache = switchPageCache(true, config)!;
    expect(toConfig({ ...toDraft(config), page_cache: { ...page_cache, exclude: ' /members \n\n/' } }, []).page_cache).toEqual({ enabled: true, seconds: 300, disk_mb: 256, exclude: ['/members', '/'] });
    expect(wrong({ page_cache: { ...page_cache, seconds: 0, disk_mb: 5, exclude: 'members' } })).toEqual(['page_cache.seconds', 'page_cache.disk_mb', 'page_cache.exclude']);
    expect(wrong({ page_cache: { ...page_cache, exclude: '/x\n'.repeat(51) } })).toEqual(['page_cache.exclude']);

    const stored = { ...config, page_cache: { enabled: true, seconds: 60, disk_mb: 100, exclude: ['/a'] } };
    expect(toConfig(toDraft(stored), config.basic_auth_users)).toEqual(stored);
    expect(switchPageCache(false, stored)).toEqual({ enabled: false, seconds: 60, disk_mb: 100, exclude: '/a' });
  });
  test('suggested limits only fill in the fields', () => {
    const suggested = { memory_mb: 2048, cpu_percent: 800, max_children: 32 };
    const draft = toDraft(config);
    fillSuggested(draft, suggested);
    expect(isSuggested(draft, suggested)).toBe(true);
    expect(draft).toMatchObject({ limits: { ...config.limits, memory_mb: 2048, cpu_percent: 800 }, php: { max_children: 32 } });
    expect(isSuggested(toDraft(config), suggested)).toBe(false);
  });
  test('a worker belongs to FrankenPHP', () => {
    const franken = useRuntime(toDraft(config), 'frankenphp', '8.5');
    const worker = (script: string, workers = 2) => ({ php: { ...franken.php, worker_script: script, workers } });
    expect(toConfig(franken, []).php).toEqual({ ...config.php, runtime: 'frankenphp' });
    expect(toConfig({ ...franken, ...worker(' index.php ') }, []).php).toMatchObject({ worker_script: 'index.php', workers: 2 });
    expect(wrong(worker('index.php', config.php.max_children))).toEqual([]);
    expect(wrong(worker('index.php', config.php.max_children + 1))).toEqual(['php.workers']);
    for (const script of ['', '/index.php', '../index.php', 'index', '.env.php', 'a.php/b.php', '{x}.php']) expect(wrong(worker(script)), script).toEqual(['php.worker_script']);

    const back = useRuntime({ ...franken, ...worker('index.php') }, 'fpm', config.php_version);
    expect(toConfig(back, config.basic_auth_users)).toEqual(config);
  });
});

test('reads variables pasted from a .env file', () => {
  expect(parseEnv('# comment\nexport APP_ENV=prod\n\nDSN = "smtp://a:b=c@host"\r\nEMPTY=\n')).toEqual({ variables: [{ name: 'APP_ENV', value: 'prod' }, { name: 'DSN', value: 'smtp://a:b=c@host' }, { name: 'EMPTY', value: '' }] });
  expect(parseEnv('A=1\nnot a variable').bad).toBe(2);
  expect(parseEnv('A=1\nA=2').twice).toBe('A');
});

test('offers the build steps of the server in a sensible order', () => {
  expect(offeredSteps(['npm-build', 'composer-install', 'new-step'], ['gone-step'])).toEqual(['gone-step', 'new-step', 'composer-install', 'npm-build']);
});

describe('WordPress', () => {
  const good = { title: 'Blog', admin_user: 'dana', admin_email: ' dana@example.com ', admin_password: newPassword() };
  const wrong = (change: object) => Object.entries(setupProblems({ ...good, ...change })).filter(([, problem]) => problem).map(([field]) => field);
  test('finds what the server would refuse', () => {
    expect(wrong({})).toEqual([]);
    expect(wrong(newSetup()), 'the password is there already').toEqual(['title', 'admin_user', 'admin_email']);
    expect(wrong({ admin_user: 'Dana Doe', admin_password: ' correct horse' })).toEqual(['admin_user', 'admin_password']);
  });
  test('generated passwords are long and differ', () => {
    expect(newPassword()).toMatch(/^[\w-]{24}$/);
    expect(newPassword()).not.toBe(newPassword());
    for (let i = 0; i < 200; i++) expect(newPassword()).toMatch(/^(?=.*[A-Z])(?=.*[a-z])(?=.*\d)(?=.*[-_])/);
  });
});

describe('apps', () => {
  const system = (more: object) => ({ php_versions: ['8.1', '8.4'], node_versions: ['24'], components: [{ id: 'composer', installed: true }, { id: 'mariadb', installed: true }], ...more }) as unknown as System;
  test('run with some PHP versions only', () => {
    const versions = ['8.1', '8.2', '8.5', '8.6', '8.10'];
    expect([phpFor('typo3', versions), phpFor('drupal', versions)]).toEqual([['8.2', '8.5'], ['8.5', '8.6', '8.10']]);
  });
  test('name what the server lacks', () => {
    const missing = (id: 'typo3' | 'symfony' | 'astro', more: object) => missingFor(id, system(more)).map((component) => component.id);
    expect(missing('typo3', {})).toEqual([]);
    expect(missing('typo3', { php_versions: ['8.1'], components: [{ id: 'composer', installed: false }, { id: 'mariadb', installed: false }] })).toEqual(['php8.4', 'composer', 'mariadb']);
    expect(missingFor('wordpress', system({ components: [{ id: 'mariadb', installed: false, cost: 'little' }] }))).toEqual([expect.objectContaining({ id: 'mariadb', cost: 'little' })]);
    expect(missingFor('php', system({ components: [{ id: 'postgresql', installed: false }] }), 'postgresql').map(({ id }) => id)).toEqual(['postgresql']);
    expect([missing('symfony', { components: [{ id: 'mariadb', installed: false }] }), missing('astro', { node_versions: ['20'] }), missingFor('astro', undefined)]).toEqual([[], ['node24'], []]);
  });
  test('TYPO3 is stricter with its administrator', () => {
    const setup = { title: 'Shop', admin_user: 'Dana', admin_email: 'dana@example.com', admin_password: 'correct horse battery' };
    expect(appProblems('typo3', setup)).toMatchObject({ admin_user: expect.any(String), admin_password: expect.any(String) });
    expect(Object.values(appProblems('drupal', setup)).some(Boolean)).toBe(false);
    expect(Object.values(appProblems('typo3', { ...setup, admin_user: 'dana', admin_password: newPassword() })).some(Boolean)).toBe(false);
    expect(appProblems('astro', newSetup())).toEqual({});
  });
});
