import { expect, test } from 'vitest';
import { ConsentDraft } from '#lib/features/ai/draft.svelte.ts';
import { cleanAddress, isUsable, keyPage, noticesOf, type AiProvider } from '#lib/features/ai/providers.ts';
import { groupCounts, keyOf, type Count } from '#lib/features/logcheck/logcheck.ts';

const provider = (more: Partial<AiProvider>) => ({ id: 'a', region: '', base_url: '', key_url: '', notice: 'n', own: false, key_set: false, regions: [], models: [], consents: [], ...more }) as unknown as AiProvider;
const stored = { provider: 'a', consent: true, model: 'm' };
const at = (region: string) => [provider({ region }), provider({ id: 'b' })];

test('a consent ends as soon as the data would go elsewhere', () => {
  const draft = new ConsentDraft(stored, at(''));
  draft.choose({ provider: 'b', consent: false }, at(''));
  expect([draft.value.consent, draft.withdrawn]).toEqual([false, true]);
  draft.choose({ provider: 'a', consent: true }, at(''));
  expect([draft.value.consent, draft.withdrawn, draft.dirty]).toEqual([true, false, false]);
  draft.value.model = 'mine';
  draft.update({ ...stored, consent: false }, at('eu')); // the server withdrew it with the region
  expect([draft.value.consent, draft.withdrawn, draft.value.model, draft.elsewhere]).toEqual([false, true, 'mine', false]);
});

test('a consent that is not saved yet ends with the region of its provider, but not with a new key', () => {
  const eu = [provider({}), provider({ id: 'b', region: 'eu' })];
  const draft = new ConsentDraft(stored, at(''));
  draft.choose({ provider: 'b', consent: false }, at(''));
  draft.value.consent = true;
  draft.update(stored, [provider({}), provider({ id: 'b', key_set: true })]);
  expect(draft.value.consent).toBe(true);
  draft.update(stored, eu);
  expect([draft.value.consent, draft.withdrawn]).toEqual([false, true]);
});

test('only https becomes a link, and an own server needs an address, not a key', () => {
  expect([keyPage(provider({ key_url: 'https://a.example/keys' })), keyPage(provider({ key_url: 'javascript:alert(1)' })), keyPage(provider({ key_url: 'http://a.example' }))]).toEqual(['https://a.example/keys', undefined, undefined]);
  expect([isUsable(provider({ own: true, key_set: true })), isUsable(provider({ own: true, base_url: 'http://10.0.0.5' })), isUsable(provider({ key_set: true })), isUsable()]).toEqual([false, true, true, false]);
  expect(cleanAddress(' http://10.0.0.5:11434// ')).toBe('http://10.0.0.5:11434');
});

test('the notices of the region and of each chosen model belong to the consent', () => {
  const one = provider({ region: 'eu', regions: [{ id: 'eu', name: 'Europe', notice: 'r' }], models: [{ id: 'big', name: 'Big', input: 1, output: 1, notice: 'kept' }, { id: 'small', name: 'Small', input: 1, output: 1, notice: '' }] });
  expect(noticesOf(one, ['big', 'small', 'big']).map(({ notice }) => notice)).toEqual(['n', 'r', 'kept']);
  expect(noticesOf(one, ['small']).map(({ notice }) => notice)).toEqual(['n', 'r']);
});

test('findings leave their group, everything else has exactly one', () => {
  const count = (what: string, more: Partial<Count> = {}): Count => ({ what, title: what, now: 1, percent: false, verdict: 'ok', ...more });
  const groups = groupCounts([count('ssh_sources'), count('requests', { site_id: 1 }), count('open_alerts'), count('ssh_failed_sign_ins', { verdict: 'critical' }), count('requests', { site_id: 2, verdict: 'suspicious' })]);
  expect(Object.values(groups).map((list) => list.map(keyOf))).toEqual([['ssh_failed_sign_ins 0', 'requests 2'], ['ssh_sources 0'], ['open_alerts 0'], ['requests 1']]);
});
