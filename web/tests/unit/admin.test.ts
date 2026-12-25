import { describe, expect, test } from 'vitest';
import { SseParser } from '#lib/events/connection.ts';
import { changeLines, countdown, isRepeatable } from '#lib/features/agents/change.ts';
import { sshConfig } from '#lib/features/agents/client.ts';
import { cents } from '#lib/features/agents/money.ts';
import { newPolicy, readPolicy, writePolicy } from '#lib/features/agents/policy.ts';
import { parseInline, parseMarkdown } from '#lib/features/assistant/markdown.ts';
import { readable } from '#lib/features/audit/action.ts';
import { splitNetworks, warningsFor } from '#lib/features/settings/access.ts';
import { componentGroups } from '#lib/features/system/components.ts';
import { reachOf } from '#lib/features/system/ports.ts';
import { duration, period } from '#lib/format.ts';

test('only a change about one thing can be allowed for an hour', () => {
  const change = { agent: 'Ops agent', tier: 'change', tool: 'update_site', site_id: 1 } as const;
  const about = { ...change, site_id: undefined };
  expect([change, { ...change, tool: 'create_database' }, { ...about, tool: 'update_stack' }, { ...about, tool: 'control_service' }].map(isRepeatable)).toEqual([true, true, true, true]);
  expect(['create_site', 'create_stack', 'create_database', 'request_certificate', 'upgrade_packages'].filter((tool) => isRepeatable({ ...about, tool }))).toEqual([]);
  expect([{ ...change, tier: 'destructive' as const }, { ...change, agent: undefined }].map(isRepeatable)).toEqual([false, false]);
});

describe('answers of the AI', () => {
  test('knows blocks', () => {
    expect(parseMarkdown('# A\ntext\nmore\n\n- one\n  - two\n1. first\n```sh\n**raw**\n```\n| a | b |\n|---|---|').map((block) => block.kind)).toEqual(['heading', 'paragraph', 'list', 'list', 'code', 'code']);
    expect(parseMarkdown('```\nstill being written')).toEqual([{ kind: 'code', text: 'still being written' }]);
  });
  test.each(['[x](javascript:alert(1))', '[x](data:text/html,x)', '[x](/logout)', '[x](//evil.example)', '![x](https://evil.example/x.png)', '<img src=x onerror=alert(1)>'])('%s stays text', (text) => {
    expect(parseInline(text)).toEqual([{ kind: 'text', text }]);
  });
  test('a link carries its real address', () => {
    expect(parseInline('see [bank.example](https://еvil.example/a)!')).toEqual([{ kind: 'text', text: 'see ' }, { kind: 'link', text: 'bank.example', href: 'https://xn--vil-qdd.example/a' }, { kind: 'text', text: '!' }]);
  });
  test('stays fast with hostile text', () => {
    const start = performance.now();
    parseMarkdown('['.repeat(50_000) + '`*'.repeat(20_000));
    expect(performance.now() - start).toBeLessThan(1500);
  });
});

test('the names of events are passed on, once', () => {
  const seen: string[][] = [];
  new SseParser((data, event) => seen.push([event, data])).push('event: text\ndata: 1\n\ndata: 2\n\n');
  expect(seen).toEqual([['text', '1'], ['', '2']]);
});

test('money of the AI budget', () => {
  expect(['20', '7.5', ' 7,50 ', '0', '', '-1', '1.234', '1e3'].map(cents)).toEqual([2000, 750, 750, 0, undefined, undefined, undefined, undefined]);
});

test('the name of an agent stays one word for the shell behind SSH', () => {
  const words = (name: string) => JSON.parse(sshConfig(name, 'panel.example.com')).mcpServers.bulwarkcp.args;
  expect(words('ops-1')).toEqual(['root@panel.example.com', 'bulwarkcp', 'mcp', '--agent', 'ops-1']);
  expect(words("it's; rm").at(-1)).toBe(`'it'\\''s; rm'`);
});

describe('policy of an agent', () => {
  const policy = { ...newPolicy(), sites: ['shop', 'null'], reversible: 'run', destructive: 'ask', expires: '2027-01-31' } as const;
  test('survives writing and reading', () => {
    expect(readPolicy(writePolicy({ ...policy, sites: [...policy.sites] }))).toEqual(policy);
    expect(readPolicy(writePolicy({ ...newPolicy(), sites: undefined }))?.sites).toBeUndefined();
  });
  test('limits of newer versions are read, and older texts stay as they are', () => {
    const newer = { ...newPolicy(), files: true, approvalMinutes: 720, tokenMinutes: 43_200 };
    expect(readPolicy(writePolicy(newer))).toEqual(newer);
    expect(writePolicy(newPolicy())).not.toMatch(/files|approval_minutes/);
  });
  test.each([['deny: [get_logs]\n'], ['# a comment\n']])('one with %j is not simplified', (extra) => expect(readPolicy(writePolicy(newPolicy()) + extra)).toBeUndefined());
  test('changes on its own are never shown as "ask"', () => expect(readPolicy(writePolicy({ ...newPolicy(), change: 'ask' }).replace(/(change: .*)required/, '$1none'))).toBeUndefined());
});

test('lines and time of a proposal', () => {
  expect(changeLines('- a: 1\n-   two\n+ a: 2\n')).toEqual([{ sign: '-', text: 'a: 1' }, { sign: '-', text: '  two' }, { sign: '+', text: 'a: 2' }]);
  expect([countdown(125), countdown(-3)]).toEqual(['2:05', '0:00']);
});

test('warns before a change locks someone out', () => {
  const now = { hostname: 'a.example.com', panel_ips: ['203.0.113.7'] };
  expect(warningsFor(now, { hostname: '', panel_ips: [] })).toEqual(['tunnelOnly']);
  expect(warningsFor(now, { hostname: 'b.example.com', panel_ips: ['0.0.0.0/0'] })).toEqual(['newName', 'everyone', 'removed']);
  expect(warningsFor(now, now)).toEqual([]);
  expect(splitNetworks(' 1.2.3.4,\n::1  1.2.3.4 ')).toEqual(['1.2.3.4', '::1']);
});

test('small helpers', () => {
  expect(['UpdateSite', 'restart_site', 'AddSshKey', 'CreateApiToken'].map(readable)).toEqual(['Update site', 'Restart site', 'Add SSH key', 'Create API token']);
  expect(['127.0.0.1', '[::1]', '0.0.0.0', '*', '10.0.0.2'].map(reachOf)).toEqual(['local', 'local', 'every', 'every', 'one']);
  const parts = [{ id: 'docker', name: 'Docker', installed: false, source: '', cost: '' }, { id: 'php8.4', name: 'PHP 8.4', installed: true, source: '', cost: '' }];
  expect(componentGroups(parts, () => false).map(({ group }) => group)).toEqual(['php']);
});

test('round times in words', () => expect([300, 3600, 86_400, 90].map(period)).toEqual(['5 minutes', '1 hour', '1 day', duration(90)]));
