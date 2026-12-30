import { afterEach, expect, test, vi } from 'vitest';
import type { Schemas, SessionInfo } from '#lib/api/types.ts';
import { confirm } from '#lib/confirm.svelte.ts';
import { afterSaving, changes, Draft, takeFresh } from '#lib/draft.svelte.ts';
import { parseInline } from '#lib/features/assistant/markdown.ts';
import { changeAiSettings } from '#lib/features/assistant/queries.ts';
import { settingsOf } from '#lib/features/docker/stack.ts';
import { fieldInDraft } from '#lib/features/sites/settings/form.ts';
import { fillHours } from '#lib/features/sites/traffic/requests.ts';
import { accessOf } from '#lib/features/users/access.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';
import { setSession } from '#lib/session.svelte.ts';

afterEach(() => void vi.unstubAllGlobals());

test('a form follows the server until somebody edits it', () => {
  const draft = new Draft({ name: 'a', on: true });
  draft.follow({ name: 'b', on: true });
  expect(draft.value.name).toBe('b');
  draft.value.name = 'mine';
  draft.follow({ name: 'b', on: true });
  expect([draft.dirty, draft.elsewhere]).toEqual([true, false]);
  draft.follow({ name: 'theirs', on: true });
  expect([draft.value.name, draft.elsewhere]).toEqual(['mine', true]);
  draft.reset();
  expect([draft.value.name, draft.dirty]).toEqual(['theirs', false]);
  draft.value.name = 'mine again';
  draft.saved();
  expect([draft.dirty, draft.elsewhere]).toEqual([false, false]);
  draft.follow({ name: 'theirs', on: true }); // not edited since
  expect(draft.value.name).toBe('theirs');
  draft.value.name = 'typed on';
  draft.saved({ name: 'sent', on: true });
  expect([draft.dirty, draft.elsewhere]).toEqual([true, false]);
});

test('one value can follow the server while the rest is edited', () => {
  const draft = new Draft({ name: 'a', on: true });
  draft.value.name = 'mine';
  draft.follow({ name: 'a', on: false });
  draft.adopt('on', false);
  expect([draft.value, draft.elsewhere]).toEqual([{ name: 'mine', on: false }, false]);
});

test('only what differs counts as a change', () => {
  expect(changes({ a: 1, list: ['x'], b: 'y' }, { a: 1, list: ['x', 'z'], b: 'y' })).toEqual({ list: ['x', 'z'] });
});

test('saving access keeps what somebody else changed meanwhile', () => {
  const limits = { sites: 1, databases: 1, disk_mb: 1, memory_mb: 64, cpu_percent: 5, shell: false };
  const user = (more: Partial<Schemas['User']>) => ({ id: 2, role: 'viewer', disabled: true, site_ids: [1], ...more }) as Schemas['User'];
  expect(accessOf(user({}), { site_ids: [1, 6] })).toEqual({ role: 'viewer', disabled: true, site_ids: [1, 6] });
  expect(accessOf(user({}), { role: undefined, disabled: false })).toEqual({ role: 'viewer', disabled: false, site_ids: [1] });
  expect(accessOf(user({}), { role: 'admin' }).site_ids).toEqual([]);
  expect(accessOf(user({ role: 'customer', customer: { limits } as Schemas['CustomerAccount'] }), { disabled: false }).customer).toEqual(limits);
});

test('a second question waits for the first', async () => {
  const question = (title: string) => ({ title, body: '', action: 'Do it' });
  const answers = Promise.all([confirm.ask(question('one')), confirm.ask(question('two')), confirm.ask(question('three'))]);
  for (const [title, choice] of [['one', 'action'], ['two', undefined], ['three', 'other']] as const) {
    await vi.waitFor(() => expect(confirm.current?.title).toBe(title));
    confirm.finish(choice);
    confirm.finish('action'); // a double click answers only what is on screen
  }
  expect(await answers).toEqual(['action', undefined, 'other']);
});

test('an error of the server finds its redirect behind an empty row', () => {
  const redirects = [{ from: ' ', to: '', code: 301 }, { from: '/a', to: '/b', code: 301 }, { from: '', to: '', code: 301 }, { from: '/c', to: 'x', code: 301 }] as Schemas['Redirect'][];
  expect(['redirects.0.from', 'redirects.1.to', 'domains'].map((field) => fieldInDraft({ redirects, error_pages: [], workers: [] }, field))).toEqual(['redirects.1.from', 'redirects.3.to', 'domains']);
});

test('hours without requests count 0 and have no answer time', () => {
  const row = (hour: number) => ({ hour: hour * 3600, requests: 5, visitors: 1, bytes: 9, s2xx: 5, s3xx: 0, s4xx: 0, s5xx: 1, avg_ms: 40 });
  const line = fillHours([row(8), row(10)], 4, 11 * 3600 + 5);
  expect(line.map(({ hour }) => hour / 3600)).toEqual([8, 9, 10, 11]);
  expect([line.map(({ requests }) => requests), line.map(({ avg_ms }) => avg_ms)]).toEqual([[5, 0, 5, 0], [40, null, 40, null]]);
});

test('the status of a stack is no change of its settings', () => {
  const stack = { limits: { memory_mb: 64, cpu_percent: 5, tasks: 16 }, ports: [{ port: 1, container_port: 1, protocol: 'tcp', open: false, http: false }] } as unknown as Schemas['Stack'];
  expect(settingsOf({ ...stack, state: 'stopped', ports: [{ ...stack.ports[0]!, sources: [] }] } as Schemas['Stack'])).toEqual(settingsOf(stack));
});

test('links work in browsers without URL.parse', () => {
  vi.stubGlobal('URL', class extends URL { static override parse = undefined as never; });
  expect(parseInline('[a](https://example.com) [b](https://[)')).toEqual([{ kind: 'link', text: 'a', href: 'https://example.com/' }, { kind: 'text', text: ' [b](https://[)' }]);
});

test('stopping the assistant sends the newest settings and nothing that is only shown', async () => {
  const stored = { enabled: true, provider: 'anthropic', model: 'm', small_model: 's', budget_cents: 5000, consent: true, files: false, summary: false };
  const sent: unknown[] = [];
  vi.stubGlobal('fetch', async (request: Request) => {
    if (request.method === 'GET') return Response.json({ ...stored, key_set: true, used_cents: 412, notice: 'text', provider_name: '', notices: [], providers: [] });
    sent.push(await request.json());
    return new Response(null, { status: 204 });
  });
  queryClient.setQueryData(keys.ai.settings, { ...stored, budget_cents: 1 });
  setSession({ state: 'full', csrf: '', version: '', reauth_until: Date.now() / 1000 + 600 } as SessionInfo);
  await changeAiSettings({ enabled: false });
  expect(sent).toEqual([{ ...stored, enabled: false }]);
});

test('variables typed while the form was saved are not taken for stored', () => {
  const sent = [{ name: 'A', value: '1', stored: false }, { name: '', value: '', stored: false }, { name: 'B', value: '2', stored: false }];
  const now = [{ name: 'A', value: '1', stored: false }, { name: '', value: '', stored: false }, { name: 'B', value: 'newer', stored: false }, { name: 'C', value: '3', stored: false }];
  expect(afterSaving(now, sent)).toEqual([{ name: 'A', value: '', stored: true }, { name: 'B', value: 'newer', stored: false }, { name: 'C', value: '3', stored: false }]);
});

test('a plan from an old copy follows the server until somebody changes it', () => {
  const draft = { hour: 2 };
  let saved = takeFresh(draft, JSON.stringify(draft), { hour: 3 });
  expect([draft.hour, saved]).toEqual([3, '{"hour":3}']);
  draft.hour = 5;
  saved = takeFresh(draft, saved, { hour: 4 });
  expect([draft.hour, saved]).toEqual([5, '{"hour":4}']);
});
