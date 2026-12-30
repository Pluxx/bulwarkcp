import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test, useTheme } from './fixtures.ts';

const dialog = (page: Page, name: string | RegExp) => page.getByRole('dialog', { name });
async function identify(page: Page) {
  await dialog(page, 'Confirm it’s you').getByLabel('Code from your authenticator app').fill('123456');
  await page.keyboard.press('Enter');
}
async function noOverflow(page: Page) {
  expect(await page.evaluate(() => document.querySelector('#main')!.scrollWidth - document.querySelector('#main')!.clientWidth)).toBe(0);
}
/** Where the browser ends after the sign-in: nothing answers there. */
async function answerOf(page: Page) {
  const link = page.getByRole('link', { name: /^Open the sign-in/ });
  await expect(link).toHaveAttribute('rel', /noopener/);
  await expect(link).toHaveAttribute('target', '_blank');
  return `http://127.0.0.1:53682/?state=${new URL((await link.getAttribute('href'))!).searchParams.get('state')}&code=4%2Fabc`;
}

test('a plan with ZIP files: password of the panel once, second place, and a warning without a password', async ({ page, start }) => {
  await start({ backups: 'two' });
  await page.goto('/backups?site=1');
  await settled(page);
  await page.getByRole('radio', { name: 'Snapshots (recommended)' }).check();
  await expect(page.getByLabel('Password of the ZIP files')).toHaveCount(0);
  await page.getByRole('radio', { name: 'One ZIP file' }).check();
  const password = page.getByLabel('Password of the ZIP files', { exact: true });
  await password.selectOption('No password');
  await expect(page.getByRole('alert')).toContainText('leave this server without protection');
  await expectAccessible(page);
  await page.getByRole('checkbox', { name: 'Also send to a second place' }).uncheck();
  await expect(page.getByRole('alert')).toHaveCount(0);
  await expect(page.getByText('anybody who gets the file can read the site')).toBeVisible();
  await page.getByRole('checkbox', { name: 'Also send to a second place' }).check();
  await expect(page.getByLabel('Second target').getByRole('option', { name: 'Old box (only snapshots)' })).toBeDisabled();
  await password.selectOption('Choose my own');
  await page.getByLabel('Your password', { exact: true }).fill('too short');
  await page.getByRole('button', { name: 'Save schedule' }).click();
  await expect(page.getByText(/^Use 12 to 64 letters/)).toBeVisible();
  await password.selectOption('New one, made by the panel and shown once');
  await page.getByRole('checkbox', { name: /^Also use it for the \d+ other sites/ }).check();
  await page.getByRole('button', { name: 'Save schedule' }).click();
  const once = dialog(page, 'Store this password now');
  await expect(once).toContainText('fallow-ember-quartz-drift-2093');
  await expect(page.getByText(/^Schedule saved for \d+ sites$/)).toBeVisible();
  const plans = await (await page.context().request.get('/api/backup-plans')).json();
  expect(plans.length).toBeGreaterThan(2);
  for (const { plan } of plans) expect(plan).toMatchObject({ format: 'zip', target_id: 2, second_target_id: 3, zip_encrypted: true });
  await expectAccessible(page);
  await once.getByRole('checkbox').check();
  await once.getByRole('button', { name: 'Done' }).click();
  await expect(password).toHaveValue('keep');
});

test('the backups of both places, each with its result, download and restore', async ({ page, start }) => {
  await start({ backups: 'two' });
  await page.goto('/backups?site=1');
  await settled(page);
  await expect(page.getByText(/^First place, On this server:/)).toBeVisible();
  await expect(page.getByText('The second backup did not work the last time.')).toBeVisible();
  await expect(page.getByRole('row').nth(1)).toContainText(/ZIP.*Encrypted/);
  await expect(page.getByRole('row').nth(2)).toContainText('Not encrypted');
  const download = page.waitForEvent('download');
  await page.getByRole('link', { name: /^Download the ZIP from/ }).first().click();
  await identify(page); // the whole site is in it
  expect((await download).url()).toContain(`/api/sites/1/backups/raw?id=${'a'.repeat(64)}&place=first`);
  await page.getByRole('tab', { name: 'Drive' }).click();
  await expect(page.getByRole('row').nth(1)).toContainText('Not encrypted');
  await expect(page.getByRole('link', { name: /^Download the ZIP/ })).toHaveCount(0);
  await expectAccessible(page);
  await page.getByRole('button', { name: /^Restore the backup from/ }).first().click();
  const wizard = dialog(page, /^Restore a backup of/);
  await expect(wizard).toContainText('from Drive');
  await wizard.getByRole('button', { name: 'Unpack into the folder' }).click();
  await page.getByRole('link', { name: 'Open the restored copy in Files' }).click();
  await expect(page).toHaveURL(/path=\.restore-cccccccc$/);
  await page.goto('/backups');
  await expect(page.getByRole('row').filter({ hasText: 'Second backup failed' })).toContainText(/shop\.example\.com.*On this server, Drive/);
});

test('a target is checked on a schedule and at once', async ({ page, start }) => {
  await start();
  await page.goto('/backups/targets');
  await settled(page);
  const row = page.getByRole('row').filter({ hasText: 'Storage box' });
  await expect(row).toContainText('Passed on');
  const often = row.getByLabel('How often to check Storage box');
  await expect(often).toHaveValue('7');
  await often.selectOption('Every month');
  await expect(page.getByText('Saved', { exact: true })).toBeVisible();
  await expect(often).toHaveValue('30');
  await row.getByLabel('Load databases when checking Storage box').check();
  await page.reload();
  await expect(row.getByLabel('Load databases when checking Storage box')).toBeChecked();
  await expect(often).toHaveValue('30');
  await expectAccessible(page);
  await page.screenshot({ path: '/tmp/bcp-targets.png' });
  await row.getByRole('button', { name: 'Check Storage box now' }).click();
  await expect(page.getByText('Check the backups at Storage box').first()).toBeVisible();
});

test('Google Drive: an app of one’s own, the sign-in, and the address that doesn’t load', async ({ page, start }) => {
  await start();
  await page.goto('/backups/targets');
  await settled(page);
  await page.getByRole('button', { name: 'Add target' }).click();
  const add = dialog(page, 'Add backup target');
  await add.getByLabel('Name', { exact: true }).fill('Drive');
  await add.getByLabel('Where to store backups').selectOption('Google Drive');
  await add.getByLabel('Folder name').fill('BulwarkCP');
  await add.getByRole('button', { name: 'Next' }).click();
  const cloud = dialog(page, 'Connect Google Drive');
  await expect(cloud.getByRole('heading', { name: 'Register an app of your own' })).toBeFocused();
  await expect(cloud.getByText('Google ends the access after a week')).toBeVisible();
  const links = cloud.getByRole('listitem').getByRole('link');
  await expect(links).not.toHaveCount(0);
  for (const link of await links.all()) await expect(link).toHaveAttribute('rel', /noopener/);
  await cloud.getByRole('button', { name: 'Next' }).click();
  await expect(cloud.getByText('Enter the client ID of your app.')).toBeVisible();
  await expectAccessible(page);
  await cloud.getByLabel('Client ID').fill('123-abc.apps.googleusercontent.com');
  await cloud.getByLabel('Client secret', { exact: true }).fill('GOCSPX-secret');
  await cloud.getByRole('button', { name: 'Next' }).click();
  await identify(page);
  await expect(cloud.getByRole('heading', { name: 'Sign in and copy the address' })).toBeVisible();
  const answer = await answerOf(page);
  const address = cloud.getByLabel('Address of the page that doesn’t load');
  await address.fill('https://accounts.google.com/');
  await cloud.getByRole('button', { name: 'Connect', exact: true }).click();
  await expect(cloud.getByText('Copy the whole address from the address bar of the browser.')).toBeVisible();
  await expectAccessible(page);
  await address.fill(answer);
  await cloud.getByRole('button', { name: 'Connect', exact: true }).click();
  const once = dialog(page, 'Store this password now');
  await expect(once).toContainText('correct-horse-battery-staple-7741');
  await once.getByRole('checkbox').check();
  await once.getByRole('button', { name: 'Done' }).click();
  await expect(page.getByRole('row').filter({ hasText: 'gdrive:BulwarkCP' })).toContainText('Connected');
});

test('OneDrive: access that ended is renewed with what is stored', async ({ page, start }) => {
  await start({ backups: 'two' });
  await page.goto('/backups/targets');
  await settled(page);
  const row = page.getByRole('row').filter({ hasText: 'Office' });
  await expect(row).toContainText('Access ended');
  await row.getByRole('button', { name: 'Connect Office again' }).click();
  const cloud = dialog(page, 'Connect OneDrive');
  await expect(cloud.getByText('http://localhost:53682/')).toBeVisible();
  await expectAccessible(page);
  await cloud.getByRole('button', { name: 'Next' }).click();
  await identify(page);
  await cloud.getByLabel('Address of the page that doesn’t load').fill(await answerOf(page));
  await cloud.getByRole('button', { name: 'Connect', exact: true }).click();
  await expect(cloud).toHaveCount(0);
  await expect(row).toContainText('Connected');
});

test('without the feature no cloud storage is offered, and ZIP files stay on this server', async ({ page, start }) => {
  await start({ backups: 'two', features: 'databases' });
  await page.goto('/backups/targets');
  await settled(page);
  await expect(page.getByRole('button', { name: /^Connect .* again$/ })).toHaveCount(0);
  await page.getByRole('button', { name: 'Add target' }).click();
  await expect(dialog(page, 'Add backup target').getByLabel('Where to store backups').getByRole('option', { name: 'Google Drive' })).toHaveCount(0);
  await page.goto('/backups?site=1');
  await expect(page.getByLabel('Target', { exact: true }).getByRole('option', { name: 'Storage box (cloud storage is off)' })).toBeDisabled();
  await expect(page.getByRole('link', { name: 'Go to features' })).toBeVisible();
});

test('a customer sees both places, but not where they are', async ({ page, start }) => {
  await start({ role: 'customer', backups: 'two' });
  await page.route('**/api/sites/*/backup-plan', async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...(await response.json()), target_id: 2, second_target_id: 3, format: 'zip', zip_encrypted: true, enabled: true } });
  });
  await page.goto('/backups');
  await settled(page);
  await expect(page.getByRole('tab')).toHaveText(['First place', 'Second place']);
  await expect(page.getByText('One ZIP file for each backup, encrypted')).toBeVisible();
  await expect(page.locator('#main')).not.toContainText(/Drive|On this server/);
});

for (const theme of ['light', 'dark'] as const) {
  test(`narrow and ${theme}: plan, lists, targets and the sign-in fit`, async ({ page, start }) => {
    await start({ backups: 'two' });
    await useTheme(page, theme);
    await page.setViewportSize({ width: 390, height: 800 });
    await page.goto('/backups?site=1');
    await settled(page);
    await noOverflow(page);
    await expectAccessible(page);
    await page.goto('/backups/targets');
    await settled(page);
    await noOverflow(page);
    expect(await page.getByRole('table').evaluate((table) => table.scrollWidth - table.parentElement!.clientWidth), 'the table').toBeLessThanOrEqual(0);
    await page.getByRole('button', { name: 'Connect Office again' }).click();
    const body = dialog(page, 'Connect OneDrive').locator('[data-body]');
    expect(await body.evaluate((element) => element.scrollWidth - element.clientWidth)).toBe(0);
    await expectAccessible(page);
  });
}
