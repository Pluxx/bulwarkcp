import { describe, expect, test } from 'vitest';
import { staleKeys } from '../../src/lib/events/invalidate.ts';
import { isPanelPassword, rebuildState, type RebuildItem } from '../../src/lib/features/panel-backup/queries.ts';
import { isAddress, panelUrl, warningsFor } from '../../src/lib/features/settings/access.ts';
import { command, effectsOf, portTooHigh, testUser, type SshInput } from '../../src/lib/features/ssh/ssh.ts';
import { servicesWithLog } from '../../src/lib/features/system/journal.ts';

describe('SSH', () => {
  const now: SshInput = { port: 22, root_login: 'yes', password_login: true };
  const admins = [{ user: 'root', keys: 0 }, { user: 'robin', keys: 2 }, { user: 'deploy', keys: 0 }];

  test('without passwords only accounts with a key get in', () => {
    expect(effectsOf(now, { ...now, password_login: false }, admins)).toEqual({ effects: ['passwordOff', 'rootKeys'], shutOut: ['root', 'deploy'], someone: true });
  });
  test('nobody left is refused, also when only root has a key and may not sign in', () => {
    const only = [{ user: 'root', keys: 1 }, { user: 'deploy', keys: 0 }];
    expect(effectsOf(now, { ...now, password_login: false }, only).someone).toBe(true);
    expect(effectsOf(now, { ...now, root_login: 'no', password_login: false }, only).someone).toBe(false);
    expect(effectsOf(now, { ...now, root_login: 'no' }, [{ user: 'root', keys: 1 }]).someone).toBe(false);
  });
  test('"yes" for root means nothing more while passwords are off', () => {
    const off = { ...now, root_login: 'keys', password_login: false } as const;
    expect(effectsOf(off, { ...off, root_login: 'yes' }, admins).effects).toEqual([]);
    expect(effectsOf(off, { ...off, port: 2222 }, admins)).toEqual({ effects: ['port'], shutOut: [], someone: true });
  });
  test('the account to test with has a key and is not root if possible', () => {
    expect(testUser(admins, now)).toBe('robin');
    expect(testUser([{ user: 'root', keys: 1 }, { user: 'deploy', keys: 0 }], now)).toBe('root');
    expect(testUser([], now)).toBeUndefined();
  });
  test('the command names the port only if it is another one, and never the end of a tunnel', () => {
    expect(command('ssh', 22, 'robin', 'panel.example.com')).toBe('ssh robin@panel.example.com');
    expect(command('ssh', 2222, 'robin', '[2001:db8::1]')).toBe('ssh -p 2222 robin@2001:db8::1');
    expect(command('ssh-copy-id', 22, undefined, 'localhost')).toBe('ssh-copy-id <user>@<server>');
  });
});

test('a new SSH port is below 1024, one that is there may stay', () => {
  expect([portTooHigh(1023, 22), portTooHigh(1024, 22), portTooHigh(2222, 2222)]).toEqual([false, true, false]);
});

test('the password of the panel backup', () => {
  expect(['exactly12chr', 'eleven char', ' twelve chars', 'tab\tin between', 'ä'.repeat(300)].map(isPanelPassword)).toEqual([true, false, false, false, false]);
});

test('the panel at an IP address', () => {
  expect(['203.0.113.7', '2001:db8::1', 'panel.example.com', '300.1.1.1'].map(isAddress)).toEqual([true, true, false, false]);
  expect([panelUrl('2001:db8::1'), panelUrl('panel.example.com')]).toEqual(['https://[2001:db8::1]', 'https://panel.example.com']);
  const before = { hostname: 'panel.example.com', panel_ips: ['198.51.100.0/24'] };
  expect(warningsFor(before, { ...before, hostname: '203.0.113.7' })).toEqual(['address']);
});

test('the list after a return knows what is left', () => {
  const items = (['done', 'skipped', 'failed', 'waiting'] as const).map((state, id): RebuildItem => ({ id, kind: 'site', name: `s${id}`, state, error: '' }));
  expect(rebuildState(items)).toEqual({ settled: 2, failed: 1, waiting: 1, running: false, open: 2 });
});

test('a backup of the panel refreshes its list once, not while it runs', () => {
  const event = (state: 'running' | 'done') => staleKeys({ type: 'job', data: { id: 1, kind: 'panel.backup', title: '', state, error: '' } });
  expect(event('done')).toContainEqual(['panel-backup']);
  expect(event('running')).not.toContainEqual(['panel-backup']);
});

test('only services with a log of their own are offered', () => {
  const unit = (name: string, installed = true) => ({ name, installed, active: 'active', sub: '', memory: 0 });
  expect(servicesWithLog([unit('nginx'), unit('php8.4-fpm'), unit('cron'), unit('crowdsec', false)])).toEqual(['nginx', 'php8.4-fpm']);
});
