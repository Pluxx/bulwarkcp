import { expect, test } from 'vitest';
import { fieldName } from '../../src/lib/features/history/fields.ts';
import { isLong, plainText, valueText, wayBack } from '../../src/lib/features/history/history.ts';
import { describeCheck, looksRight } from '../../src/lib/features/monitoring/uptime.ts';
import { nameInUrl } from '../../src/lib/features/sites/files/paths.ts';
import { cronInput, describeRuns, fromLocalInput, onceState, toLocalInput } from '../../src/lib/features/sites/schedule.ts';
import { problemsOf, sameConfig, toConfig, toDraft } from '../../src/lib/features/sites/settings/form.ts';
import { allZones, isZone, sameClock } from '../../src/lib/zones.ts';
import { siteConfig } from '../../mock/world.ts';

test('settings have the names of their forms, unknown ones none', () => {
  expect(['php.memory_mb', 'redirects.0.to', 'redirects', 'some_new.setting', 'constructor'].map(fieldName)).toEqual(['Memory per request (MB)', 'Redirects (0.to)', 'Redirects', undefined, undefined]);
});

test('stored values in words', () => {
  expect(['true', 'false', '', 'a\nb', '{broken', '[secret]'].map((value) => valueText('x', value))).toEqual(['On', 'Off', 'empty', 'a\nb', '{broken', 'secret, not shown']);
  expect([isLong('x', '1', '2'), isLong('x', '1', 'a\nb'), isLong('x', 'a'.repeat(81))]).toEqual([false, true, true]);
  expect(plainText('rules', '{"enabled":true,"port":80,"rate_per_minute":0,"sources":[]}\n{"port":22}')).toBe('Active: On, Port: 80\nPort: 22');
  expect([plainText('compose', '{"port":1}'), plainText('countries', 'DE'), plainText('x', '')]).toEqual(['{"port":1}', 'Germany', '']);
});

test('going back starts from what is set now', () => {
  expect(wayBack([{ field: 'a', before: '1', after: '2' }, { field: 'b', before: '1', after: '2', later: '3' }, { field: 'c', before: '1', after: '2', later: '1' }, { field: 'd', before: '1', after: '2', later: '' }]))
    .toEqual([{ field: 'a', from: '2', to: '1' }, { field: 'b', from: '3', to: '1' }, { field: 'd', from: '', to: '1' }]);
});

test('each kind of check has its own form of address', () => {
  const good = { http: ['https://a.example/'], tcp: ['a.example:993', '[2001:db8::1]:22', '203.0.113.7:1'], certificate: ['a.example', 'a.example:8443'], file: ['var/a.csv', 'a'] } as const;
  const bad = { http: ['a.example', 'https://'], tcp: ['a.example', 'a.example:0', 'a.example:70000', 'https://a.example:1'], certificate: ['https://a.example', '', 'a b'], file: ['', '/etc/passwd', 'a/../../b', 'var/'] } as const;
  for (const kind of ['http', 'tcp', 'certificate', 'file'] as const) {
    for (const target of good[kind]) expect(looksRight(kind, target), `${kind} ${target}`).toBe(true);
    for (const target of bad[kind]) expect(looksRight(kind, target), `${kind} ${target}`).toBe(false);
  }
  expect(describeCheck({ kind: 'file', keyword: '', options: { max_age_minutes: 1440, min_bytes: 1024 } })).toBe('File, at most 1 day old, at least 1 KiB');
  expect(describeCheck({ keyword: '' })).toBe('Web page');
});

test('a command that runs once is planned, done or missed', () => {
  const now = 1_800_000_000;
  const state = (once_at: number, ran?: number) => onceState({ schedule: '', once_at, ...(ran && { last_run: new Date(ran * 1000).toISOString() }) }, now);
  expect([state(0), state(now + 60), state(now + 60, now - 60), state(now - 60), state(now - 600), state(now - 600, now - 599)]).toEqual([undefined, 'planned', 'planned', 'planned', 'missed', 'done']);
  expect(fromLocalInput(toLocalInput(now))).toBe(now - (now % 60));
  expect(fromLocalInput('')).toBeNaN();
  expect(describeRuns({ schedule: '*:0/5', once_at: 0 })).toBe('Every 5 minutes');
  expect(describeRuns({ schedule: '', once_at: now })).toMatch(/^Once, .*2027/);
});

test('switching a command keeps all its settings', () => {
  const job = { id: 1, name: 'a', schedule: '', command: ['a'], timeout_s: 60, enabled: true, catch_up: true, once_at: 5, last_run: 'x' };
  expect(cronInput(job)).toEqual({ name: 'a', schedule: '', command: ['a'], timeout_s: 60, enabled: true, catch_up: true, once_at: 5 });
});

test('the name of a file comes from its address', () => {
  expect(['https://a.example/x/file%20one.zip?v=1', 'https://a.example/', 'https://a.example/a%2Fb', 'https://a.example/%zz', 'ftp://a.example/b', 'nonsense'].map(nameInUrl)).toEqual(['file one.zip', '', '', '', '', '']);
});

test('PHP settings that are left at their default are not sent and are no change', () => {
  const php = siteConfig('a.example').php;
  const config = siteConfig('a.example', { php: { ...php, timezone: '', max_input_vars: 0, session_minutes: 0, opcache: true }, mail: false });
  expect(toConfig(toDraft(config), []).php).toEqual(php);
  expect(sameConfig(config, siteConfig('a.example'))).toBe(true);
  const set = siteConfig('a.example', { php: { ...php, timezone: 'Europe/Berlin', max_input_vars: 5000, session_minutes: 60, opcache: false }, mail: true });
  expect(toConfig(toDraft(set), [])).toEqual(set);
  expect(problemsOf({ ...toDraft(set), php: { ...set.php, timezone: 'Berlin', max_input_vars: 1.5 } })).toMatchObject({ 'php.timezone': expect.any(String), 'php.max_input_vars': expect.any(String), 'php.session_minutes': false });
});

test('time zones: current names, and whether two clocks differ', () => {
  expect(allZones()).toEqual(expect.arrayContaining(['UTC', 'Europe/Berlin', 'Asia/Kolkata']));
  expect(allZones()).not.toContain('Asia/Calcutta');
  expect(['Europe/Berlin', 'UTC', 'Etc/GMT+5', 'Berlin', '', 'Europe/Nowhere'].map(isZone)).toEqual([true, true, true, false, false, false]);
  const summer = 1_783_000_000;
  expect([sameClock('Europe/Berlin', 'Europe/Paris', summer), sameClock('Europe/Berlin', 'Europe/London', summer)]).toEqual([true, false]);
});
