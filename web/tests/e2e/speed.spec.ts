import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test, useTheme } from './fixtures.ts';

const dialog = (page: Page) => page.getByRole('dialog').last();
const speed = '/sites/1/settings?tab=speed';
async function save(page: Page) {
  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByText('You have unsaved changes')).toHaveCount(0);
}
async function fits(page: Page) {
  await page.setViewportSize({ width: 390, height: 800 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  await expectAccessible(page);
}

test('everything for speed is off until it is switched on', async ({ page, start }) => {
  await start();
  await page.goto(speed);
  await settled(page);
  await expect(page.getByRole('radio', { name: 'Save memory (default)' })).toBeChecked();
  await expect(page.getByLabel('Keep finished pages')).not.toBeChecked();
  await expect(page.getByRole('button', { name: 'Clear cache' })).toHaveCount(0);

  await page.getByRole('radio', { name: 'Fast' }).check();
  await page.getByLabel('Keep finished pages').check();
  await page.getByLabel('Keep pages for (seconds)').fill('0');
  await page.getByLabel('Never keep these paths').fill('members');
  await page.getByRole('tab', { name: 'Access' }).click();
  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByLabel('Keep pages for (seconds)')).toBeFocused();
  await expect(page.getByText('“members” is not a path')).toBeVisible();
  await expectAccessible(page);

  await page.getByLabel('Keep pages for (seconds)').fill('600');
  await page.getByLabel('Never keep these paths').fill('/members');
  await save(page);
  await expect(page.getByText('The page cache is in use.')).toBeVisible();
  await page.reload();
  await expect(page.getByRole('radio', { name: 'Fast' })).toBeChecked();
  await expect(page.getByLabel('Keep pages for (seconds)')).toHaveValue('600');
  await expect(page.getByLabel('Never keep these paths')).toHaveValue('/members');

  await page.getByRole('button', { name: 'Clear cache' }).click();
  await expect(page.getByText('Page cache cleared')).toHaveCount(1);
  await page.getByRole('button', { name: 'More actions' }).click();
  await page.getByRole('menuitem', { name: 'Clear cache' }).click();
  await expect(page.getByText('Page cache cleared')).toHaveCount(2);
  await fits(page);
});

test('a paused page cache says why and what to do', async ({ page, start }) => {
  await start();
  await useTheme(page, 'dark');
  await page.goto(speed);
  await page.getByLabel('Keep finished pages').check();
  await page.getByRole('tab', { name: 'Access' }).click();
  await page.getByLabel('Blocked addresses').fill('203.0.113.7');
  await save(page);
  await page.getByRole('tab', { name: 'Speed' }).click();
  await expect(page.getByText('Empty both lists under “Access”')).toBeVisible();
  await fits(page);
});

test('suggested limits are filled in, not saved', async ({ page, start }) => {
  await start();
  await page.goto('/sites/1/settings?tab=runtime');
  await page.locator('summary').filter({ hasText: 'Limits' }).click();
  await page.getByRole('button', { name: 'Fill in' }).click();
  const memory = page.getByLabel('Memory (MB)', { exact: true });
  await expect(memory).toBeFocused();
  await expect(memory).toHaveValue('2048');
  await expect(page.getByLabel('Requests at the same time')).toHaveValue('32');
  await expect(page.getByRole('button', { name: 'Fill in' })).toHaveCount(0);
  await expect(page.getByText('You have unsaved changes')).toBeVisible();
  await page.getByRole('button', { name: 'Discard' }).click();
  await expect(memory).toHaveValue('512');
});

test('a customer uses the options but sees nothing about the server', async ({ page, start }) => {
  await start({ role: 'customer' });
  await page.goto(speed);
  await page.getByLabel('Keep finished pages').check();
  await expect(page.getByText('Counts towards your storage.')).toBeVisible();
  await save(page);
  await page.getByRole('button', { name: 'Clear cache' }).click();
  await expect(page.getByText('Page cache cleared')).toBeVisible();
  await page.getByRole('tab', { name: 'Runtime' }).click();
  await page.locator('summary').filter({ hasText: 'Limits' }).click();
  await expect(page.getByLabel('Memory (MB)', { exact: true })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Fill in' })).toHaveCount(0);
  await page.goto('/databases');
  await settled(page);
  await expect(page.getByRole('button', { name: 'Memory of MariaDB' })).toHaveCount(0);
});

test('an app has the page cache only, a static site nothing', async ({ page, start }) => {
  await start();
  await page.goto('/sites/4/settings?tab=speed');
  await expect(page.getByLabel('Keep finished pages')).toBeVisible();
  await expect(page.getByRole('radio', { name: 'Fast' })).toHaveCount(0);
  await page.goto('/sites/3/settings');
  await expect(page.getByRole('tab', { name: 'Access' })).toBeVisible();
  await expect(page.getByRole('tab', { name: 'Speed' })).toHaveCount(0);
});

test('the memory of a database server changes after a warning', async ({ page, start }) => {
  await start();
  await page.goto('/databases');
  await settled(page);
  const change = page.getByRole('button', { name: 'Memory of MariaDB' });
  await change.click();
  await expect(dialog(page).getByRole('radio', { name: 'Small (default)' })).toBeChecked();
  await expect(dialog(page).getByRole('button', { name: 'Change and restart' })).toBeDisabled();
  await dialog(page).getByRole('radio', { name: 'Medium' }).check();
  await expect(dialog(page).getByText('MariaDB restarts for this.')).toBeVisible();
  await fits(page);
  await dialog(page).getByRole('button', { name: 'Change and restart' }).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await change.click();
  await expect(dialog(page).getByRole('radio', { name: 'Medium' })).toBeChecked(); // also when the job ends only now
});

test('a failed look at the database memory can be tried again', async ({ page, start }) => {
  await start();
  await page.goto('/databases?tab=postgresql');
  await page.route('**/api/database-memory', (route) => route.fulfill({ status: 500, json: { code: 'internal', message: 'The server did not answer.' } }));
  await page.getByRole('button', { name: 'Memory of PostgreSQL' }).click();
  await expect(dialog(page).getByText('The server did not answer.')).toBeVisible({ timeout: 15_000 });
  await page.unroute('**/api/database-memory');
  await dialog(page).getByRole('button', { name: /again/i }).click();
  await expect(dialog(page).getByRole('radio', { name: 'Large' })).toBeVisible();
});
