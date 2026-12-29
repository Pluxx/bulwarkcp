import { expect, expectAccessible, settled, test } from './fixtures.ts';

test('tooltips come fast, for the pointer and the keyboard, and never as slow browser ones', async ({ page, start }) => {
  await start();
  await page.goto('/sites');
  await settled(page);
  const tip = page.locator('.tip');
  const jobs = page.getByRole('button', { name: 'Jobs' });
  await jobs.hover();
  await expect(tip).toHaveText('Jobs', { timeout: 1000 });
  await expectAccessible(page);
  await tip.hover(); // stays, so that its text can be selected
  await page.waitForTimeout(300);
  await expect(tip).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(tip).toBeHidden();

  await page.mouse.move(600, 500);
  await page.getByRole('link', { name: 'BulwarkCP' }).first().focus();
  await page.keyboard.press('Tab');
  await expect(tip).toBeVisible();
  await expect(page.locator('main [title], header [title], aside [title]')).toHaveCount(0);
});
