import { describe, expect, test } from 'vitest';
import { copyFolder, planState, isZipPassword, refusal, repositoryOf, zipPasswordOf, type Target } from '../../src/lib/features/backups/backup.ts';
import { fieldProblem, isStackName, movePort, otherNotes, serviceNames, setupPort, stackName, tunnelCommand, fieldValues, type Port } from '../../src/lib/features/docker/stack.ts';
import { expiryOf, parseDomains } from '../../src/lib/features/certificates/certificate.ts';
import { unwatched } from '../../src/lib/features/monitoring/uptime.ts';
import { skippedText } from '../../src/lib/features/sites/skipped.ts';
import { looksLikeNetwork, parseSources, portsText } from '../../src/lib/features/firewall/rules.ts';
import { lastMark } from '../../src/lib/trial.svelte.ts';

const port = (port: number, protocol: 'tcp' | 'udp' = 'udp'): Port => ({ port, container_port: port, protocol, open: true, http: false });

describe('backups', () => {
  test('the address is taken with or without its prefix', () => {
    expect(repositoryOf('s3', ' https://s3.example.net/a ')).toBe('s3:https://s3.example.net/a');
    expect(repositoryOf('rest', 'rest:https://b.example.net/')).toBe('rest:https://b.example.net/');
  });
  test('a run without a good end counts as failed after a while, not at once', () => {
    const now = Math.floor(Date.now() / 1000);
    const plan = { target_id: 1, hour: 3, keep_daily: 7, keep_weekly: 4, keep_monthly: 6, enabled: true };
    const plans = [
      { site_id: 1, plan: { ...plan, last_ok_at: now - 90_000, last_run_at: now - 60 } }, { site_id: 2, plan: { ...plan, last_ok_at: now - 190_000, last_run_at: now - 90_000 } },
      { site_id: 3, plan: { ...plan, enabled: false, last_run_at: now - 90_000 } }, { site_id: 4, plan },
      { site_id: 6, plan: { ...plan, last_ok_at: now - 90_000, last_run_at: now - 91_000, second_target_id: 2, second_last_ok_at: now - 190_000 } },
      { site_id: 7, plan: { ...plan, last_ok_at: now - 90_000, last_run_at: now - 91_000, second_target_id: 2, second_last_ok_at: 0 } }, // added after that run
    ];
    expect([1, 2, 3, 4, 5, 6, 7].map((id) => planState(plans, id))).toEqual(['good', 'failed', 'off', 'never', 'none', 'second', 'good']);
  });
  test('what a target can take', () => {
    const target = (kind: Target['kind']): Target => ({ id: 1, name: '', repository: '', kind, signed_out: false, created_at: 0, check_days: 0, check_load: false, last_check_at: 0, last_check_ok_at: 0 });
    const off = (['local', 's3', 'b2', 'rest', 'sftp', 'gdrive', 'onedrive'] as const).map((kind) => [refusal(target(kind), 'snapshots', false), refusal(target(kind), 'zip', false)]);
    expect(off).toEqual([[undefined, undefined], [undefined, 'cloudOff'], [undefined, 'cloudOff'], [undefined, 'snapshotsOnly'], [undefined, 'snapshotsOnly'], ['cloudOff', 'cloudOff'], ['cloudOff', 'cloudOff']]);
    expect([refusal(target('gdrive'), 'zip', true), refusal(target('rest'), 'zip', true)]).toEqual([undefined, 'snapshotsOnly']);
  });
  test('the password of ZIP files is only touched when asked', () => {
    expect((['keep', 'make', 'own', 'none'] as const).map((mode) => zipPasswordOf(mode, 'x'))).toEqual([{}, { generate_zip_password: true }, { zip_password: 'x' }, { zip_password: '' }]);
    expect(['correct horse', 'too short', ' correct horse', 'pässwort-pässwort', 'x'.repeat(65)].map(isZipPassword)).toEqual([true, false, false, false, false]);
  });
  test('folder of an unpacked backup', () => expect(copyFolder({ id: '4f2a91c04f2a91c0', time: '', size: 0, format: 'snapshots', encrypted: true, download: false })).toBe('.restore-4f2a91c0'));
});

describe('many sites at once', () => {
  const site = (id: number, state = 'active') => ({ id, state, domain: `s${id}.example.com` }) as never;
  test('suspended sites need no uptime check', () => {
    expect(unwatched([site(1)], [{ site_id: 1, kind: 'file' } as never])).toHaveLength(1);
    expect(unwatched([site(1), site(2), site(3, 'suspended')], [{ site_id: 1 } as never]).map(({ id }) => id)).toEqual([2]);
  });
  test('reasons name the site', () => {
    expect(skippedText([{ site_id: 2, reason: 'No.' }, { site_id: 9, reason: 'Gone.' }], [site(2)])).toBe('s2.example.com: No.\n#9: Gone.');
  });
});

describe('stacks', () => {
  test('names', () => {
    expect(stackName('uptime-kuma', ['uptimekuma', 'uptimekuma2'])).toBe('uptimekuma3');
    expect([isStackName('app2'), isStackName('2app'), isStackName('my-app')]).toEqual([true, false, false]);
  });
  test('ports of one range move together, others stay', () => {
    expect(movePort([port(2456), port(2457), port(9000), port(9001, 'tcp')], 0, 3000).map((p) => p.port)).toEqual([3000, 3001, 9000, 9001]);
  });
  test('the form of a stack starts with its stored answers, never with a secret', () => {
    const fields = [{ name: 'n', label: 'N', type: 'int', default: '5' }, { name: 'p', label: 'P', type: 'password', default: '' }, { name: 'b', label: 'B', type: 'bool', default: '' }] as const;
    expect(fieldValues(fields)).toEqual({ n: '5', p: '', b: 'false' });
    expect(fieldValues(fields, [{ name: 'n', value: '', set: false }, { name: 'p', set: true }])).toEqual({ n: '', p: '', b: 'false' });
  });
  test('service names from container names', () => {
    const container = (name: string) => ({ id: name, name, image: '', state: 'running', status: '' }) as never;
    expect(serviceNames({ name: 'shop', containers: [container('shop-db-1'), container('shop-web-1'), container('shop-web-2')] })).toEqual(['db', 'web']);
  });
  test('answers to recipe fields', () => {
    const int = { name: 'n', label: 'N', type: 'int', default: '', min: 1, max: 9 } as const;
    expect(['', 'x', '0', '9'].map((value) => fieldProblem(int, value))).toEqual([undefined, 'number', 'range', undefined]);
    expect(fieldProblem({ ...int, type: 'bool', required: true }, 'false')).toBe('accept');
    expect(fieldProblem({ ...int, type: 'password', required: true }, '')).toBeUndefined();
  });
  test('the tunnel leads to the web port of the stack', () => {
    expect(setupPort([port(25565), { ...port(13001, 'tcp'), http: true }])).toBe(13001);
    expect(setupPort([port(25565)])).toBeUndefined();
    expect(tunnelCommand(13001)).toBe('ssh -L 13001:127.0.0.1:13001 <user>@<server>');
    expect(otherNotes(['The first visitor becomes the admin.', 'Works only over HTTPS.'])).toEqual(['Works only over HTTPS.']);
  });
});

describe('certificates', () => {
  const DAY = 86_400;
  test('expiry in days', () => {
    const at = (days: number, state: 'valid' | 'failed' | 'pending' = 'valid') => expiryOf({ state, not_after: days && 1e9 + days * DAY }, 1e9);
    expect([at(60), at(3.5, 'failed'), at(-0.2), at(0, 'pending'), at(0, 'failed')]).toEqual([
      { state: 'valid', days: 60 }, { state: 'expiring', days: 3 }, { state: 'expired', days: -1 }, { state: 'pending', days: 0 }, { state: 'failed', days: 0 },
    ]);
  });
  test('domains from free text', () => expect(parseDomains('a.example.com, b.example.com\na.example.com')).toEqual(['a.example.com', 'b.example.com']));
});

describe('firewall', () => {
  test('ports and sources', () => {
    expect(portsText({ protocol: 'udp', port: 2456, port_end: 2457 })).toBe('UDP 2456–2457');
    expect(parseSources('10.0.0.0/8,\n10.0.0.0/8 2001:db8::/32')).toEqual(['10.0.0.0/8', '2001:db8::/32']);
    expect(['10.0.0.1', '2001:db8::/32', 'office'].map(looksLikeNetwork)).toEqual([true, true, false]);
  });
  test('the countdown is read out at marks only', () => expect([60, 46, 45, 7, 3].map(lastMark)).toEqual([60, 60, 45, 10, 5]));
});
