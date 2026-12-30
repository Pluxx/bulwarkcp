import { readFileSync } from 'node:fs';
import { expect, test, vi } from 'vitest';

type Window = { url: string; focused: boolean };
/** Runs static/sw.js as a browser would, with these windows open. */
function worker(windows: Window[]) {
  const listeners: Record<string, (event: object) => void> = {};
  const showNotification = vi.fn(async () => {});
  const openWindow = vi.fn(async () => {});
  const shown = windows.map((one) => ({ ...one, focus: vi.fn(async () => {}), postMessage: vi.fn() }));
  const self = {
    location: { origin: 'https://panel.example' }, registration: { showNotification }, clients: { matchAll: async () => shown, openWindow }, skipWaiting: () => {},
    addEventListener: (name: string, run: (event: object) => void) => (listeners[name] = run),
  };
  new Function('self', readFileSync('static/sw.js', 'utf8'))(self);
  const fire = async (name: string, event: object) => {
    let work: Promise<unknown> = Promise.resolve();
    listeners[name]!({ ...event, waitUntil: (one: Promise<unknown>) => (work = one) });
    await work;
  };
  return {
    showNotification, openWindow, windows: shown,
    push: (call: object) => fire('push', { data: { json: () => call } }),
    click: (data: object) => fire('notificationclick', { notification: { close: () => {}, data } }),
  };
}
const at = (path: string, focused = true): Window => ({ url: `https://panel.example${path}`, focused });
const alert = { title: 'Disk full', text: 'server', tag: 'alert-1', page: '/monitoring/alerts' };
const job = { title: 'Back up shop', text: 'Finished', tag: 'job-5', page: '/jobs?job=5', quiet: true };
const console = { title: 'Claude Code', text: 'Waits', tag: 'console-3', page: '/coding/1?console=3', console: 3, first: true };

test.each([
  ['an alert, also in the open panel', alert, at('/'), 1],
  ['a job while the panel is in front', job, at('/sites'), 0],
  ['a job while the panel is behind', job, at('/sites', false), 1],
  ['a console that somebody looks at', console, at('/coding/1'), 0],
  ['a console next to the one in front', console, at('/coding/1?console=4'), 1],
])('%s', async (_, call, window, times) => {
  const sw = worker([window]);
  await sw.push(call);
  expect(sw.showNotification).toHaveBeenCalledTimes(times);
});

test('a click opens the page, or goes to the window that shows it', async () => {
  const sw = worker([at('/coding/1', false), at('/monitoring/alerts', false), at('/jobs', false)]);
  await sw.click({ page: console.page, console: 3 });
  expect(sw.windows[0]!.postMessage).toHaveBeenCalledWith({ console: 3 });
  await sw.click({ page: alert.page });
  expect(sw.windows[1]!.focus).toHaveBeenCalled();
  expect(sw.openWindow).not.toHaveBeenCalled();
  await sw.click({ page: job.page });
  expect(sw.openWindow).toHaveBeenLastCalledWith('/jobs?job=5');
  await sw.click({ page: 'https://evil.example/' });
  expect(sw.openWindow).toHaveBeenLastCalledWith('/');
});
