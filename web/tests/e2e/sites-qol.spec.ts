import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test } from './fixtures.ts';

const open = async (page: Page, path: string) => {
  await page.goto(path);
  await settled(page);
};

test('a note, tags and a favourite, with the keyboard', async ({ page, start }) => {
  await start();
  await open(page, '/sites/3');
  await page.getByRole('button', { name: 'Edit notes' }).click();
  await expect(page.getByText('its customer too')).toBeVisible();
  await page.getByLabel('Note', { exact: true }).fill('Ask before changes');
  await page.getByLabel('Tags', { exact: true }).fill('Live, docs');
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByText('Ask before changes')).toBeVisible();

  await open(page, '/sites');
  const star = page.getByRole('button', { name: 'Favourite docs.example.net' });
  await star.focus();
  await page.keyboard.press('Enter');
  await expect(star).toHaveAttribute('aria-pressed', 'true');
  await expect(star).toBeFocused();
  await expect(page.locator('tbody tr').first()).toContainText('docs.example.net');
  await page.getByLabel('Filter by tag').selectOption('live');
  await expect(page.locator('tbody tr')).toHaveCount(1);
  await expectAccessible(page);
});

test('several sites at once say what is left out', async ({ page, start }) => {
  await start();
  await open(page, '/sites');
  await page.getByRole('checkbox', { name: 'Choose shop.example.com' }).check();
  await page.getByRole('checkbox', { name: 'Choose docs.example.net' }).check();
  await page.getByRole('button', { name: 'Restart…' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('button', { name: 'Restart sites' }).click();
  await expect(dialog).toContainText('docs.example.net: This site has no PHP or app to restart.');
  await expectAccessible(page);
});
