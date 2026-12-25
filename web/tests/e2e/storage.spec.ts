import { expect, settled, test } from './fixtures.ts';

test('the panel starts when the browser blocks its storage', async ({ page, start }) => {
  await start();
  await page.addInitScript(() => Object.defineProperty(window, 'localStorage', { get: () => { throw new DOMException('blocked', 'SecurityError'); } }));
  await page.goto('/');
  await settled(page);
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
});
