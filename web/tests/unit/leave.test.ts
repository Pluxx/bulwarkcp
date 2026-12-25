import { expect, test, vi } from 'vitest';
import { confirm } from '#lib/confirm.svelte.ts';
import { guardLeave } from '#lib/features/sites/leave.ts';

type Navigation = { cancel: () => void; to: { url: URL }; willUnload: boolean };
const router = vi.hoisted(() => ({ before: (_: unknown) => {}, goto: vi.fn(async (_: URL) => {}) }));
vi.mock('$app/navigation', () => ({ beforeNavigate: (callback: typeof router.before) => (router.before = callback), goto: router.goto }));

/** Whether the navigation was stopped. */
function navigate(path: string): boolean {
  const cancel = vi.fn();
  router.before({ cancel, to: { url: new URL(path, 'http://localhost') }, willUnload: false } satisfies Navigation);
  return cancel.mock.calls.length > 0;
}

test('several navigations get one question, and the last one counts', async () => {
  guardLeave(() => 'Work would be lost.');
  expect([navigate('/one'), navigate('/two')]).toEqual([true, true]);
  confirm.finish();
  await vi.waitFor(() => expect(confirm.current).toBeUndefined());
  expect(router.goto).not.toHaveBeenCalled();

  expect([navigate('/one'), navigate('/two')]).toEqual([true, true]);
  router.goto.mockImplementation(async () => expect(navigate('/two')).toBe(false)); // the agreed one passes
  confirm.finish('action');
  await vi.waitFor(() => expect(router.goto).toHaveBeenCalledOnce());
  expect(router.goto.mock.calls[0]![0].pathname).toBe('/two');
  await new Promise((done) => setTimeout(done));
  expect(confirm.current).toBeUndefined(); // no second question was waiting
  expect(navigate('/three')).toBe(true); // guarded again
  confirm.finish();
});
