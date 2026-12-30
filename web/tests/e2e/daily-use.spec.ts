import { expect, expectAccessible, test } from './fixtures.ts';

test('sites and stacks opened last are in the sidebar and in the search', async ({ page, start }) => {
  await start();
  await page.goto('/sites');
  await expect(page.getByRole('heading', { name: 'Recently opened' })).toHaveCount(0);
  await page.goto('/docker/1');
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  await page.goto('/sites/1');
  const recent = page.getByRole('list', { name: 'Recently opened' }).getByRole('link');
  await expect(recent).toHaveCount(2);
  await expect(recent.first()).toHaveAttribute('href', '/sites/1');
  await expectAccessible(page);
  await page.keyboard.press('Control+k');
  await expect(page.getByRole('option').first()).toContainText('Recently opened');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/\/sites\/1$/);
});

test('letters are shortcuts, except in fields and when they are turned off', async ({ page, start }) => {
  await start();
  await page.goto('/');
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  await page.keyboard.press('g');
  await page.keyboard.press('s');
  await expect(page).toHaveURL(/\/sites$/);
  await page.keyboard.press('/');
  const search = page.getByRole('combobox', { name: 'Search and commands' });
  await expect(search).toBeFocused();
  await page.keyboard.type('gd?');
  await expect(search).toHaveValue('gd?');
  await page.keyboard.press('Escape');
  await page.keyboard.press('?');
  const help = page.getByRole('dialog', { name: 'Keyboard shortcuts' });
  await expect(help).toContainText('Sites');
  await expectAccessible(page);
  await help.getByRole('switch', { name: 'Shortcuts of one or two letters' }).click();
  await page.keyboard.press('Escape');
  await expect(help).toHaveCount(0);
  await page.keyboard.press('g');
  await page.keyboard.press('d');
  await page.keyboard.press('?');
  await expect(help).toHaveCount(0);
  await expect(page).toHaveURL(/\/sites$/);
});
