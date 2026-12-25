import { beforeEach, expect, test, vi } from 'vitest';
import type { SessionInfo } from '#lib/api/types.ts';

/** Enough of the browser's storage: its keys are properties. */
function storage(content: Record<string, string>) {
  const store = { ...content };
  const hidden = { getItem: (key: string) => store[key] ?? null, setItem: (key: string, value: string) => void (store[key] = value), removeItem: (key: string) => void delete store[key] };
  return Object.defineProperties(store, Object.fromEntries(Object.entries(hidden).map(([key, value]) => [key, { value }])));
}
const replace = vi.fn();
const info = (id: number, state = 'full') => ({ state, csrf: '', version: '', features: [], user: { id, role: 'owner' } }) as unknown as SessionInfo;
async function page(content: Record<string, string> = {}) {
  vi.resetModules(); // a full load
  vi.stubGlobal('sessionStorage', storage(content));
  return import('#lib/session.svelte.ts');
}
beforeEach(() => {
  replace.mockClear();
  vi.stubGlobal('location', { replace, origin: 'http://localhost' });
});

test('another person in the same tab gets a clean page and sees nothing of the one before', async () => {
  const { session, setSession } = await page();
  setSession(info(1));
  sessionStorage.setItem('bcp.jobs', '[7]');
  sessionStorage.setItem('other', 'x');
  setSession({ state: 'anonymous', csrf: '', version: '' });
  setSession(info(0, 'second_factor')); // the server does not tell yet who it is
  expect(session.leaving).toBe(false);
  setSession(info(2));
  setSession(info(2));
  await vi.waitFor(() => expect(replace).toHaveBeenCalledOnce());
  expect(replace).toHaveBeenCalledWith('/');
  expect([session.leaving, session.user?.id === 2]).toEqual([true, false]);
  expect(Object.keys(sessionStorage)).toEqual(['other']);
});

test('the same person goes on after the session has expired', async () => {
  const { session, setSession } = await page();
  setSession(info(1));
  sessionStorage.setItem('bcp.jobs', '[7]');
  setSession({ state: 'anonymous', csrf: '', version: '' });
  setSession(info(1));
  expect([session.leaving, session.user?.id, sessionStorage.getItem('bcp.jobs')]).toEqual([false, 1, '[7]']);
  expect(replace).not.toHaveBeenCalled();
});

test('a new page drops what somebody else left in the tab, without loading again', async () => {
  const other = await page({ 'bcp.user': '1', 'bcp.jobs': '[7]' });
  other.setSession(info(2));
  expect([sessionStorage.getItem('bcp.jobs'), sessionStorage.getItem('bcp.user')]).toEqual([null, '2']);
  const same = await page({ 'bcp.user': '2', 'bcp.jobs': '[8]' });
  same.setSession(info(2));
  expect(sessionStorage.getItem('bcp.jobs')).toBe('[8]');
  expect(replace).not.toHaveBeenCalled();
});

test('jobs that this person may not see or that are gone are not asked for again', async () => {
  await page({ 'bcp.user': '1', 'bcp.jobs': '[7,8,9]' });
  const status: Record<string, number> = { 7: 404, 8: 403, 9: 502 };
  vi.stubGlobal('fetch', async ({ url }: Request) => new Response('{}', { status: status[url.split('/').at(-1)!]!, headers: { 'Content-Type': 'application/json' } }));
  const { announceJobs } = await import('#lib/jobs.svelte.ts');
  announceJobs();
  await vi.waitFor(() => expect(sessionStorage.getItem('bcp.jobs')).toBe('[9]'));
});

test('a failed job that was deleted since is forgotten, and whoever waits for a job goes on', async () => {
  await page({ 'bcp.user': '1', 'bcp.jobs': '[7]' });
  const failed = { job: { id: 7, title: 'Fix', state: 'failed', error: 'No' }, log: [] };
  let answer = () => Response.json(failed);
  vi.stubGlobal('fetch', async () => answer());
  const { announceJobs, jobOver, startJob } = await import('#lib/jobs.svelte.ts');
  announceJobs();
  await jobOver(7);
  expect(sessionStorage.getItem('bcp.jobs')).toBe('[7]'); // told again until somebody looks
  answer = () => Response.json({}, { status: 404 });
  const other = jobOver(await startJob(Promise.resolve({ job_id: 8 })));
  announceJobs(); // the next load
  await other;
  await vi.waitFor(() => expect(sessionStorage.getItem('bcp.jobs')).toBe('[]'));
});
