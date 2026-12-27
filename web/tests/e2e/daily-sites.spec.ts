import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test, useTheme } from './fixtures.ts';

const dialog = (page: Page) => page.getByRole('dialog').last();
const open = async (page: Page, path: string) => {
  await page.goto(path);
  await settled(page);
};

test('logs: filters are kept in the address and can be cleared', async ({ page, start }) => {
  await start();
  await open(page, '/sites/1/logs');
  await page.getByLabel('Status').selectOption('4xx: refused or not found');
  await page.getByLabel('Search for').fill('wp-login');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/search=wp-login&status=4xx/);
  await expect(page.locator('.log-line').first()).toContainText('wp-login.php');
  await page.reload();
  await expect(page.getByLabel('Search for')).toHaveValue('wp-login');

  await page.getByRole('button', { name: 'Cron', exact: true }).click();
  await expect(page).toHaveURL(/log=cron&search=wp-login$/);
  await expect(page.getByText('No line matches these filters.')).toBeVisible();
  await page.getByLabel('Search for').fill('archive');
  await page.keyboard.press('Enter');
  await page.getByRole('button', { name: 'Visits', exact: true }).click();
  await expect(page.getByText('No line matches in the part of the log')).toBeVisible();

  await page.getByLabel('Time', { exact: true }).selectOption('From … to …');
  await page.getByLabel('From', { exact: true }).fill('2026-12-24T01:00');
  await page.getByLabel('To', { exact: true }).fill('2026-12-23T01:00');
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page.getByText('Enter a time after the start.')).toBeVisible();
  await page.getByLabel('To', { exact: true }).fill('2026-12-25T01:00');
  await page.getByRole('button', { name: 'Search', exact: true }).click();
  await expect(page).toHaveURL(/from=\d+&to=\d+/);
  await expect(page.getByRole('switch', { name: 'Follow' })).toBeDisabled();
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Clear filters' }).click();
  await expect(page).toHaveURL(/logs\?log=access$/);
  await expect(page.getByLabel('Search for')).toBeFocused();
});

test('errors are marked with the keyboard, and a viewer only looks', async ({ page, start }) => {
  await start();
  await open(page, '/sites/1/logs');
  await page.getByRole('tab', { name: 'Logs' }).focus();
  await page.keyboard.press('ArrowRight');
  const row = page.getByRole('row', { name: /Uncaught TypeError/ });
  await expect(row).toContainText('New since the last deploy');
  await row.getByRole('button', { name: /^Mark as done/ }).focus();
  await page.keyboard.press('Enter');
  await expect(row).toHaveCount(0);
  await page.getByRole('button', { name: 'Done (2)' }).click();
  await expect(row.getByRole('button', { name: /^Open again/ })).toBeVisible();

  await start({ role: 'viewer' });
  await open(page, '/sites/1/logs?tab=errors');
  await expect(row).toBeVisible();
  await expect(page.getByRole('button', { name: /Mark as done|Look now/ })).toHaveCount(0);
  await start({ features: 'none' });
  await open(page, '/sites/1/logs?tab=errors');
  await expect(page.getByRole('heading', { name: 'Error overview is switched off' })).toBeVisible();
});

test('slow pages and the domain check load only when asked', async ({ page, start }) => {
  await start();
  const asked: string[] = [];
  page.on('request', (request) => /slow-pages|domain-check/.test(request.url()) && asked.push(request.url()));
  await open(page, '/sites/1/traffic');
  expect(asked).toEqual([]);
  await page.locator('summary').filter({ hasText: 'Slowest pages' }).click();
  await expect(page.getByRole('row', { name: /\/export\/orders/ })).toBeVisible();
  await page.getByRole('group', { name: 'Time range of the slowest pages' }).getByRole('button', { name: '7 d' }).click();
  await expect(page.getByText('older requests are missing')).toBeVisible();

  await open(page, '/sites/1/settings');
  expect(asked).toHaveLength(2);
  await page.getByRole('button', { name: 'Check domains' }).click();
  await expect(page.getByText('End the record with -all or ~all')).toBeVisible();
  await expect(page.getByText('_dmarc.shop.example.com')).toBeVisible();
});

test('previews: settings, a branch by hand, password and delete', async ({ page, start }) => {
  await start();
  await open(page, '/sites/1/deploy');
  await page.getByRole('button', { name: 'Show the password of fix/menu' }).click();
  await expect(page.getByText('vT7m-Qk2r-9sLd')).toBeVisible();
  await page.getByRole('button', { name: 'Settings', exact: true }).click();
  await dialog(page).getByLabel('Previews at the same time').fill('50');
  await dialog(page).getByRole('button', { name: 'Save' }).click();
  await expect(dialog(page).getByText('Enter a whole number from 1 to 20.')).toBeVisible();
  await expectAccessible(page);
  await dialog(page).getByLabel('Previews at the same time').fill('3');
  await dialog(page).getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);

  await page.getByRole('button', { name: 'Deploy a branch' }).click();
  await dialog(page).getByLabel('Branch').fill('gone');
  await page.keyboard.press('Enter');
  await expect(dialog(page).getByText('no such branch')).toBeVisible();
  await dialog(page).getByLabel('Branch').fill('new-look');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('link', { name: 'Site of new-look' })).toBeVisible();

  await start({ confirm: 'off' });
  await open(page, '/sites/1/deploy');
  await page.getByRole('button', { name: 'Delete the preview of fix/menu' }).click();
  await expect(dialog(page)).toContainText('fix-menu.preview.shop.example.com goes offline');
  await dialog(page).getByRole('button', { name: 'Delete preview' }).click();
  await expect(page.getByRole('link', { name: 'Site of fix/menu' })).toHaveCount(0);

  await open(page, '/sites/2/deploy');
  await page.getByRole('button', { name: 'Set up Git deploy' }).click();
  await expect(dialog(page).getByLabel('Page to open')).toHaveValue('/');
});

test('settings: workers, error pages and protected paths are saved', async ({ page, start }) => {
  await start();
  await open(page, '/sites/1/settings');
  await page.getByRole('button', { name: 'Add error page' }).click();
  await page.getByLabel('File').fill('404.html');
  await page.getByRole('tab', { name: 'Access' }).click();
  await page.getByLabel('Only below these paths').fill('/admin');
  await page.getByRole('tab', { name: 'Runtime' }).click();
  await page.locator('summary').filter({ hasText: 'Permanent commands' }).click();
  await page.getByRole('button', { name: 'Symfony Messenger' }).click();
  await expect(page.getByLabel('Command', { exact: true })).toHaveValue('php bin/console messenger:consume async');
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByLabel('File')).toBeFocused();
  await page.getByLabel('File').fill('/404.html');
  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByText('Add a login first')).toBeVisible();
  await page.getByRole('button', { name: 'Add login' }).click();
  await dialog(page).getByLabel('User name').fill('editor');
  await dialog(page).getByRole('textbox', { name: 'Password', exact: true }).fill('a long password');
  await dialog(page).getByRole('button', { name: 'Save login' }).click();
  await expect(page.getByRole('button', { name: 'Remove the login editor' })).toBeVisible();
  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByText('You have unsaved changes')).toHaveCount(0);
  await page.getByRole('button', { name: 'Remove the login editor' }).click();
  await expect(page.getByText('First empty the list of paths')).toBeVisible();
  await page.reload();
  await page.getByRole('tab', { name: 'Domains' }).click();
  await expect(page.getByLabel('File')).toHaveValue('/404.html');
  await page.getByRole('tab', { name: 'Runtime' }).click();
  await expect(page.locator('summary').filter({ hasText: 'Run all the time: messenger' })).toBeVisible();
  await open(page, '/sites/1/logs?log=app');
  await expect(page.getByRole('button', { name: 'PHP and commands' })).toBeVisible();
  await open(page, '/sites/3/settings?tab=runtime');
  await expect(page.getByText('Permanent commands')).toBeVisible();
});

test('packages: Composer updates, and plugins are switched off and deleted', async ({ page, start }) => {
  await start();
  await open(page, '/sites/1/packages');
  const http = page.getByRole('row', { name: /symfony\/http-foundation/ });
  await expect(http).toContainText('CVE-2026-149602');
  await page.getByRole('button', { name: 'Install updates' }).click();
  await expect(dialog(page)).toContainText('tried on a copy first');
  await expectAccessible(page);
  await dialog(page).getByRole('button', { name: 'Install updates' }).click();
  await expect(http).not.toContainText('CVE-2026-149602');
  await open(page, '/sites/6/packages');
  await expect(page.getByText('comes from a Git repository')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Install updates' })).toHaveCount(0);

  await open(page, '/sites/2/packages');
  await expect(page.getByRole('link', { name: /Wordfence/ })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Delete Akismet Anti-spam' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Switch off Akismet Anti-spam' }).click();
  await expect(page.getByRole('button', { name: 'Switch on Akismet Anti-spam' })).toBeVisible();
  await page.getByRole('button', { name: 'Delete Old Gallery' }).click();
  await expect(dialog(page)).toContainText('Delete Old Gallery?');
  await dialog(page).getByRole('button', { name: 'Delete', exact: true }).click();
  await expect(page.getByRole('row', { name: /Old Gallery/ })).toHaveCount(0);
});

for (const theme of ['light', 'dark'] as const) {
  test(`${theme}: the new parts are accessible and fit a phone`, async ({ page, start }) => {
    test.slow();
    await start();
    await useTheme(page, theme);
    for (const [path, summary, button] of [['/sites/1/logs?tab=errors'], ['/sites/1/packages'], ['/sites/2/packages'], ['/sites/1/deploy'], ['/sites/1/traffic', 'Slowest pages'], ['/sites/1/settings', undefined, 'Check domains']] as const) {
      await open(page, path);
      if (summary) await page.locator('summary').filter({ hasText: summary }).click();
      if (button) await page.getByRole('button', { name: button }).click();
      await settled(page);
      await expectAccessible(page);
      await page.setViewportSize({ width: 360, height: 740 });
      expect(await page.evaluate(() => document.documentElement.scrollWidth), path).toBeLessThanOrEqual(360);
      await expectAccessible(page);
      await page.setViewportSize({ width: 1280, height: 720 });
    }
  });
}
