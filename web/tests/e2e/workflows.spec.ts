import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test } from './fixtures.ts';

const dialog = (page: Page) => page.getByRole('dialog');
const messages = (page: Page) => page.getByRole('region', { name: 'Messages' });
async function identify(page: Page) {
  await dialog(page).getByRole('textbox', { name: /code/i }).fill('123456');
  await page.keyboard.press('Enter');
}
async function choose(page: Page, row: string, item: string) {
  await page.getByRole('button', { name: `Actions for ${row}` }).click();
  await page.getByRole('menuitem', { name: item }).click();
}

test('backups: every site at a glance, what is missing first', async ({ page, start }) => {
  await start();
  await page.goto('/backups');
  await settled(page);
  const rows = page.getByRole('row');
  await expect(rows.nth(1)).toContainText('No backups');
  await expect(rows.last()).toContainText(/shop\.example\.com.*OK.*03:00.*Storage box/);
  await expectAccessible(page);
  await rows.last().getByRole('link').click();
  await expect(page).toHaveURL('/backups?site=1');
  await page.getByLabel('Daily').fill('9');
  await page.getByLabel('Site', { exact: true }).selectOption({ index: 1 });
  await dialog(page).getByRole('button', { name: 'Cancel' }).click();
  await expect(page).toHaveURL('/backups?site=1');
  await expect(page.getByLabel('Daily'), 'nothing typed is lost').toHaveValue('9');
  await page.getByRole('link', { name: 'All sites' }).click();
  await dialog(page).getByRole('button', { name: 'Discard changes' }).click();
  await expect(rows).toHaveCount(8);
});

test('a dialog asks before Escape throws away what was typed', async ({ page, start }) => {
  await start();
  await page.goto('/sites/1/cron');
  await page.getByRole('button', { name: 'Add command' }).click();
  const form = page.getByRole('dialog', { name: 'Add a scheduled command' });
  await expect(form).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(form, 'an untouched one just closes').toHaveCount(0);
  await page.getByRole('button', { name: 'Add command' }).click();
  await form.getByLabel('Name').fill('Mails');
  const question = page.getByRole('dialog', { name: 'Discard your changes?' });
  for (let i = 0; i < 2; i++) {
    await page.keyboard.press('Escape');
    await expect(question).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(question).toHaveCount(0);
    await expect(form.getByLabel('Name')).toHaveValue('Mails');
    await expect(form.getByLabel('Name')).toBeFocused();
  }
  await page.keyboard.press('Escape');
  await question.getByRole('button', { name: 'Discard changes' }).click();
  await expect(form).toHaveCount(0);
});

test('the new-site form asks before it is left, but not after creating', async ({ page, start }) => {
  await start();
  await page.goto('/sites/new');
  await page.getByLabel('Domain').fill('fresh.example.com');
  await page.getByRole('link', { name: 'Cancel' }).click();
  await dialog(page).getByRole('button', { name: 'Cancel' }).click();
  await expect(page.getByLabel('Domain')).toHaveValue('fresh.example.com');
  await page.getByRole('checkbox', { name: 'Tell me when it is down' }).check();
  await page.getByRole('button', { name: 'Create site' }).click();
  await expect(page).toHaveURL(/\/sites\/\d+$/);
  await expect(page.getByRole('listitem').filter({ hasText: 'Uptime' }).first()).toContainText('Not checked yet');
});

test('uptime: from a site without a check, and for all of them at once', async ({ page, start }) => {
  await start();
  await page.goto('/sites/2');
  await page.getByRole('link', { name: 'Add a check' }).click();
  await expect(dialog(page).getByLabel('Address')).toHaveValue('https://blog.example.org/');
  await dialog(page).getByRole('button', { name: 'Save check' }).click();
  await expect(page).toHaveURL('/monitoring/uptime');
  await expect(page.getByText('3 sites have no check.')).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Add the missing checks' }).click();
  await expect(messages(page)).toContainText('Check added for 3 sites');
  await expect(page.getByText(/have no check/)).toHaveCount(0);
});

test('PHP version of several sites, with the reason for those left out', async ({ page, start }) => {
  await start();
  await page.goto('/sites');
  await settled(page);
  await page.getByLabel('Filter sites').fill('example.net');
  await page.getByRole('checkbox', { name: 'Choose all shown' }).press('Space');
  await page.getByLabel('Filter sites').fill('');
  await page.getByRole('checkbox', { name: 'Choose legacy.example.com' }).check();
  await expect(page.getByText('2 chosen')).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Change PHP version…' }).click();
  await expectAccessible(page);
  await dialog(page).getByRole('button', { name: 'Change PHP version' }).click();
  await expect(dialog(page)).toContainText("docs.example.net: This site doesn't run PHP.");
  await expectAccessible(page);
  await dialog(page).getByRole('button', { name: 'Close' }).last().click();
  await expect(page.getByLabel('Filter sites')).toBeFocused();
  await expect(page.getByRole('row', { name: /legacy/ })).toContainText('PHP 8');
});

test('dumps can be downloaded and imported', async ({ page, start }) => {
  await start();
  await page.goto('/databases');
  await page.getByRole('button', { name: 'More actions for shop' }).click();
  await page.getByRole('menuitem', { name: 'Import or download a dump' }).click();
  await expectAccessible(page);
  const download = page.waitForEvent('download');
  await dialog(page).getByRole('link', { name: 'Download shop-20261223-030000.sql.gz' }).click();
  await identify(page); // the whole database leaves the server
  expect((await download).url()).toContain('/api/sites/1/dumps/raw?path=backups%2Fshop-20261223-030000.sql.gz');
  await dialog(page).getByRole('radio').first().check();
  await expect(dialog(page).getByLabel('Path of the dump')).toHaveValue('backups/shop-20261223-030000.sql.gz');
  await dialog(page).getByRole('button', { name: 'Import dump' }).click();
  await expect(dialog(page)).toHaveCount(0);
});

test('a file of an unpacked backup goes back to its place', async ({ page, start }) => {
  await start();
  await page.goto('/backups?site=1');
  await page.getByRole('button', { name: /^Restore the backup from/ }).first().click();
  await dialog(page).getByRole('button', { name: 'Unpack into the folder' }).click();
  await identify(page);
  await expect(page.getByRole('complementary', { name: 'Jobs' })).toContainText('The backup is unpacked', { timeout: 10_000 });
  await page.goto('/sites/1/files?path=.restore-4f2a91c0/app/public');
  await choose(page, 'lost.css', 'Put back');
  await expect(messages(page)).toContainText('“public/lost.css” is back in its place');
  await choose(page, 'index.php', 'Put back');
  await expect(dialog(page)).toContainText('Replace “public/index.php”?');
  await expectAccessible(page);
  await dialog(page).getByRole('button', { name: 'Replace' }).click();
  await expect(messages(page)).toContainText('“public/index.php” is back in its place');
});

test('a site that failed says where to correct it, also in its logs', async ({ page, start }) => {
  await start();
  await page.goto('/sites/7/logs');
  await page.getByRole('link', { name: 'Correct the settings' }).click();
  await expect(page).toHaveURL('/sites/7/settings');
  await expect(page.getByText('Nothing changed. You can apply the same settings again.')).toBeVisible();
  await page.getByRole('tab', { name: 'Runtime' }).click();
  await expect(page.getByRole('link', { name: 'Install another version' })).toHaveAttribute('href', '/system/components');
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Apply again' }).click();
  await expect(messages(page)).toContainText('legacy');
});

test('a failed deploy shows on the site and on its deploy page', async ({ page, start }) => {
  await page.route(/\/api\/jobs\?site_id=1/, async (route) => {
    const response = await route.fetch();
    const [first] = await response.json();
    await route.fulfill({ response, json: [{ ...first, id: 41, kind: 'site.deploy', state: 'failed', error: 'npm ci ended with code 1' }] });
  });
  await start();
  await page.goto('/sites/1');
  await expect(page.getByRole('listitem').filter({ hasText: 'The last deploy failed: npm ci ended with code 1' })).toBeVisible();
  await page.goto('/sites/1/deploy');
  await page.getByRole('main').getByRole('button', { name: 'Show log' }).click();
  await expect(page.getByRole('complementary', { name: 'Jobs' })).toBeVisible();
});

test('the focus stays near a deleted row and a saved form', async ({ page, start }) => {
  await start();
  await page.goto('/sites/1/env');
  await page.getByRole('button', { name: 'Delete APP_ENV' }).click();
  await dialog(page).getByRole('button', { name: 'Delete variable' }).click();
  await expect(page.getByRole('button', { name: 'Delete DATABASE_URL' })).toBeFocused();
  for (const name of ['DATABASE_URL', 'MAILER_DSN']) {
    await page.getByRole('button', { name: `Delete ${name}` }).click();
    await dialog(page).getByRole('button', { name: 'Delete variable' }).click();
    await expect(page.getByRole('button', { name: `Delete ${name}` })).toHaveCount(0);
  }
  await expect(page.getByRole('button', { name: 'Add variable' })).toBeFocused();
  await page.goto('/sites/1/settings?tab=access');
  await page.getByLabel('Requests per second and visitor').fill('30');
  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByText('You have unsaved changes')).toHaveCount(0);
  await expect(page.getByLabel('Requests per second and visitor')).toBeFocused();
});

test('search: a site first, its parts by many names, and nothing jumps when the server answers', async ({ page, start }) => {
  await start();
  await page.goto('/');
  await settled(page);
  let answer = () => {};
  const held = new Promise<void>((resolve) => (answer = resolve));
  await page.route(/\/api\/search/, async (route) => (await held, route.continue()));
  await page.keyboard.press('Control+k');
  const option = page.getByRole('option');
  await page.getByRole('combobox').fill('blog');
  await expect(option.first()).toHaveText(/^blog\.example\.orgSite$/);
  const before = await option.allTextContents();
  answer();
  await expect(option).not.toHaveCount(before.length);
  expect((await option.allTextContents()).slice(0, before.length)).toEqual(before);
  for (const [text, first] of [['shop rollback', /shop\.example\.com: Git deploy/], ['blog back up now', /blog\.example\.org: Back/], ['2fa', /^Account and security/], ['log out', /^Sign out/]] as const) {
    await page.getByRole('combobox').fill(text);
    await expect(option.first()).toHaveText(first);
  }
});

test('alerts that cannot be loaded are no good news', async ({ page, start }) => {
  await start();
  await page.route(/\/api\/alerts/, (route) => route.fulfill({ status: 500, json: { code: 'internal', message: 'Broken.' } }));
  await page.goto('/sites');
  await page.getByRole('button', { name: 'Alerts could not be loaded' }).click({ timeout: 15_000 });
  await expect(page.getByText('Everything is fine.')).toHaveCount(0);
  await page.unroute(/\/api\/alerts/);
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByRole('button', { name: '3 new alerts' })).toBeVisible();
});

test('a setup link pasted into the open setup page works', async ({ page, start }) => {
  await start({ state: 'setup' });
  await page.goto('/setup');
  await expect(page.getByRole('heading', { name: 'Open the setup link' })).toBeVisible();
  await page.evaluate(() => (location.hash = 'one-time-token'));
  await expect(page.getByLabel('Name')).toBeVisible();
});

test('a viewer sees no tab that is closed to them', async ({ page, start }) => {
  await start({ role: 'viewer' });
  await page.goto('/system');
  await settled(page);
  await expect(page.getByRole('link', { name: 'Components' })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Updates' })).toHaveCount(0);
  await page.goto('/sites');
  await settled(page);
  await expect(page.getByRole('checkbox')).toHaveCount(0);
});

test('one database comes back out of an unpacked backup', async ({ page, start }) => {
  await start();
  await page.goto('/databases');
  await page.getByRole('button', { name: 'More actions for shop' }).click();
  await page.getByRole('menuitem', { name: 'Import or download a dump' }).click();
  await dialog(page).getByRole('link', { name: 'Unpack it into a copy folder first' }).click();
  await expect(page).toHaveURL('/backups?site=1');
  await page.getByRole('button', { name: /^Restore the backup from/ }).first().click();
  await expect(dialog(page)).not.toContainText('Step 1 of 2');
  await dialog(page).getByRole('button', { name: 'Unpack into the folder' }).click();
  await identify(page);
  await expect(page.getByRole('complementary', { name: 'Jobs' })).toContainText('The backup is unpacked', { timeout: 10_000 });
  await page.goto('/databases');
  await page.getByRole('button', { name: 'More actions for shop' }).click();
  await page.getByRole('menuitem', { name: 'Import or download a dump' }).click();
  await dialog(page).getByRole('group', { name: 'Dumps in unpacked backups' }).getByRole('radio').check();
  await expect(dialog(page).getByLabel('Path of the dump')).toHaveValue('app/.restore-4f2a91c0/backups/shop-20261220-030000.sql.gz');
  await expect(dialog(page).getByRole('link', { name: 'Download shop-20261220-030000.sql.gz' })).toHaveAttribute('href', /^\/api\/sites\/1\/files\/raw\?path=\.restore-4f2a91c0%2F/);
  await expectAccessible(page);
});

test('a public repository is saved and deployed in one step', async ({ page, start }) => {
  await start();
  await page.goto('/sites/2/deploy');
  await page.getByRole('button', { name: 'Set up Git deploy' }).click();
  await dialog(page).getByLabel('Repository').fill('https://github.com/example/blog.git');
  await expect(dialog(page).getByRole('button', { name: 'Save', exact: true })).toBeVisible();
  await dialog(page).getByRole('button', { name: 'Save and deploy' }).click();
  await expect(page.getByText('online now')).toBeVisible();
});

test('the need for a restart shows on the updates page, too', async ({ page, start }) => {
  await start({ role: 'admin' });
  await page.goto('/system/updates');
  await expect(page.getByText(/^An update needs a restart of the server/)).toBeVisible();
});

test('components: an extension for one PHP version', async ({ page, start }) => {
  await start();
  await page.goto('/system/components');
  await page.getByRole('button', { name: 'Extensions of PHP 8.4' }).click();
  await expect(dialog(page).getByText('Always there')).toBeVisible();
  await dialog(page).getByLabel('Find an extension').fill('php8.4-solr');
  await expect(dialog(page).getByRole('listitem')).toHaveCount(1);
  await expectAccessible(page);
  await dialog(page).getByRole('button', { name: 'Install solr' }).click();
  await dialog(page).getByRole('button', { name: 'Back to the list' }).click();
  await expect(dialog(page).getByRole('button', { name: 'Remove solr' })).toBeVisible({ timeout: 15_000 });
});

test('site: WordPress updates', async ({ page, start }) => {
  await start();
  await page.goto('/sites/2');
  const list = page.getByRole('list', { name: 'Waiting updates' });
  await expect(list).toContainText('Contact Form 7');
  await page.getByRole('checkbox', { name: 'Update every day' }).check();
  await expect(page.getByRole('checkbox', { name: 'Update every day' })).toBeChecked();
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Install all updates' }).click();
  await expect(list).toHaveCount(0, { timeout: 15_000 });
});

test('settings: a restart at night and a protocol that is off', async ({ page, start }) => {
  await start();
  await page.goto('/settings');
  await page.getByLabel('Restart the server for updates').selectOption({ label: '03:00 to 04:00' });
  await page.getByRole('checkbox', { name: 'HTTP/3' }).uncheck();
  await page.getByRole('checkbox', { name: 'Save memory' }).uncheck();
  await page.getByRole('button', { name: 'Save settings' }).click();
  await identify(page);
  await expect(messages(page).getByText('Settings saved')).toBeVisible();
  await page.reload();
  await expect(page.getByLabel('Restart the server for updates')).toHaveValue('3');
  await expect(page.getByRole('checkbox', { name: 'HTTP/3' })).not.toBeChecked();
  await expect(page.getByRole('checkbox', { name: 'Save memory' })).not.toBeChecked();
});

test('checks in order stay folded, and features can be found by a word', async ({ page, start }) => {
  await start();
  await page.goto('/security');
  await expect(page.getByRole('heading', { name: 'Security updates are waiting' })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'The firewall is on' })).toHaveCount(0);
  await page.getByRole('heading', { name: 'In order' }).click();
  await expect(page.getByRole('heading', { name: 'The firewall is on' })).toBeVisible();

  await page.goto('/settings/features');
  await page.getByRole('searchbox', { name: 'Find a feature' }).fill('container');
  await expect(page.getByRole('switch', { name: 'Feature Docker' })).toBeVisible();
  await expect(page.getByRole('switch', { name: 'Feature Site terminal' })).toHaveCount(0);
  await page.getByRole('searchbox', { name: 'Find a feature' }).fill('nothing like this');
  await expect(page.getByText('No feature matches.')).toBeVisible();
});
