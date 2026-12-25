import { expect, settled, test } from './fixtures.ts';

test('animations follow the system until the account menu says otherwise', async ({ page, start }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await start();
  await page.goto('/');
  await settled(page);
  const root = page.locator('html');
  const time = () => page.locator('#sidebar').evaluate((bar) => Math.max(...getComputedStyle(bar).transitionDuration.split(',').map(parseFloat)));
  await expect(root).toHaveAttribute('data-motion', 'off');
  expect(await time()).toBe(0);

  await page.getByRole('button', { name: 'Account', exact: true }).click();
  await page.getByRole('menuitemcheckbox', { name: 'Animations' }).click();
  await expect(root).toHaveAttribute('data-motion', 'on');
  expect(await time()).toBeGreaterThan(0.2);
  await page.reload();
  await settled(page);
  await expect(root).toHaveAttribute('data-motion', 'on');
});
