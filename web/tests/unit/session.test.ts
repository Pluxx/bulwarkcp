import { beforeEach, expect, test } from 'vitest';
import type { SessionInfo } from '#lib/api/types.ts';
import { mayUseShell, limitReached } from '#lib/features/customer/limits.ts';
import { allowed, can, session, setSession } from '#lib/session.svelte.ts';

const limits = { sites: 2, databases: 5, disk_mb: 1024, memory_mb: 512, cpu_percent: 100, shell: false };
const customer = { limits, sites: 1, databases: 5, disk_bytes: 0, backup_bytes: 0 };
const as = (role: string, more: object = {}, features = ['databases', 'terminal', 'assistant', 'ssh']) => setSession({ state: 'full', csrf: '', version: '', features, user: { id: 1, role, ...more } } as unknown as SessionInfo);

beforeEach(() => as('customer', { customer }));

test('a customer may call only what is listed for customers', () => {
  expect(session.user?.role).toBe('customer');
  expect((['createSite', 'updateSite', 'createDatabase', 'listSessions'] as const).filter((id) => !allowed(id))).toEqual([]);
  // listTokens has no entry in the permission table: everybody else may call it.
  expect((['listTokens', 'askAssistant', 'openTerminal', 'previewSite', 'suspendSite', 'getHardware', 'getMetrics'] as const).filter(allowed)).toEqual([]);
  expect(can('viewer')).toBe(false);
  as('customer', { customer }, []);
  expect(allowed('createDatabase')).toBe(false);
});

test('the other roles keep their rank', () => {
  as('viewer');
  expect([allowed('listTokens'), allowed('getHardware'), allowed('askAssistant'), allowed('createSite')]).toEqual([true, true, true, false]);
});

test('limits say why nothing more can be added', () => {
  expect(limitReached('sites')).toBeUndefined();
  expect(limitReached('databases')).toContain('5 databases');
  as('customer', { customer: { ...customer, disk_bytes: 1024 ** 3 } });
  expect(limitReached('sites')).toContain('storage is full');
  as('owner');
  expect(limitReached('sites')).toBeUndefined();
});

test('a shell over SSH needs the feature and, for a customer, the permission of an owner', () => {
  expect(mayUseShell()).toBe(false);
  as('customer', { customer: { ...customer, limits: { ...limits, shell: true } } });
  expect(mayUseShell()).toBe(true);
  as('owner', {}, []);
  expect(mayUseShell()).toBe(false);
});
