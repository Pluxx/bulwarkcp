import { expect, expectAccessible, settled, test, useTheme } from './fixtures.ts';
import type { Page } from '@playwright/test';

/** Calls that the server refused; a customer's pages must not make any. */
function refusedOn(page: Page): string[] {
  const refused: string[] = [];
  page.on('response', (response) => response.status() === 403 && refused.push(`${response.request().method()} ${response.url()}`));
  return refused;
}
const PAGES = [
  '/', '/files', '/files/2?path=public', '/sites', '/sites/new', '/sites/trash', '/databases', '/certificates', '/backups', '/backups?site=2', '/jobs', '/account', '/account/sessions',
  ...['', '/files', '/settings', '/settings?tab=runtime', '/settings?tab=access', '/settings?tab=danger', '/env', '/deploy', '/cron', '/sftp', '/logs', '/traffic'].map((part) => `/sites/1${part}`), '/sites/2',
];
const CLOSED = ['/monitoring', '/monitoring/alerts', '/system', '/system/cron', '/system/components', '/docker', '/firewall', '/security', '/users', '/audit', '/agents', '/connect', '/account/tokens', '/terminal', '/terminal/1', '/backups/targets', '/certificates/dns-accounts', '/sites/1/terminal', '/sites/1/copies'];

// In parts, because each page is loaded and checked at two sizes.
const PARTS = [PAGES.slice(0, 9), PAGES.slice(9, 18), PAGES.slice(18)];
for (const theme of ['light', 'dark'] as const)
  for (const [part, pages] of PARTS.entries())
    test(`a customer opens every page of theirs and nothing is refused, ${theme}, part ${part + 1}`, async ({ page, start }) => {
      test.slow();
      await start({ role: 'customer' });
      await useTheme(page, theme);
      const refused = refusedOn(page);
      for (const path of pages) {
        await page.setViewportSize({ width: 1280, height: 800 });
        await page.goto(path);
        await settled(page);
        await expect(page.getByText('You have no access')).toHaveCount(0);
        await expectAccessible(page);
        await page.setViewportSize({ width: 360, height: 740 });
        await settled(page);
        const { width, outside } = await page.evaluate(() => ({
          width: document.documentElement.scrollWidth,
          outside: [...document.querySelectorAll('main .card, main button, main select')].filter((e) => !e.closest('.overflow-x-auto, .log') && e.getBoundingClientRect().right > 360).map((e) => e.outerHTML.slice(0, 80)),
        }));
        expect({ path, width: Math.min(width, 360), outside }).toEqual({ path, width: 360, outside: [] });
        expect(refused, path).toEqual([]);
      }
    });

test('the server and its administration stay closed to a customer', async ({ page, start }) => {
  await start({ role: 'customer' });
  const refused = refusedOn(page);
  await page.goto('/');
  await settled(page);
  await expect(page.getByRole('navigation', { name: 'Sections' }).getByRole('link')).toHaveText(['Overview', 'Sites', 'Files', 'Databases', 'Certificates', 'Backups']);
  await expect(page.getByRole('region', { name: 'Hardware' })).toHaveCount(0);
  for (const name of ['Assistant', 'Terminals']) await expect(page.getByRole('button', { name })).toHaveCount(0);
  for (const path of CLOSED) {
    await page.goto(path);
    await expect(page.getByText('You have no access to this page'), path).toBeVisible();
  }
  await page.goto('/sites/1/settings');
  await settled(page);
  await expect(page.getByRole('tab', { name: 'Own nginx rules' })).toHaveCount(0);
  await page.getByLabel('Always use HTTPS').uncheck();
  await expect(page.getByRole('button', { name: 'Save changes' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Preview changes' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Discard' }).click();
  await page.keyboard.press('Control+k');
  const palette = page.getByRole('dialog', { name: 'Search and commands' });
  const search = palette.getByRole('combobox', { name: 'Search and commands' });
  for (const word of ['terminal', 'cron of all', 'tokens', 'copies', 'uptime']) {
    await search.fill(word);
    await expect(palette).toContainText('Nothing found');
  }
  expect(refused).toEqual([]);
});

test('a customer sees the usage and creates a site', async ({ page, start }) => {
  await start({ role: 'customer' });
  const refused = refusedOn(page);
  await page.goto('/');
  const usage = page.getByRole('region', { name: 'Usage' });
  await expect(usage).toContainText('2 of 5');
  await expect(usage).toContainText('Of that backups: 1.2 GiB');
  await page.getByRole('link', { name: 'Create site' }).click();
  await expect(page.getByRole('radio', { name: 'Proxy' })).toHaveCount(0);
  await expect(page.getByRole('radio', { name: 'Node.js app' })).toHaveCount(0);
  await page.getByRole('radio', { name: 'Static files' }).check();
  await page.getByLabel('Domain').fill('*.fresh.example.com');
  await page.getByRole('button', { name: 'Create site' }).click();
  await expect(page.getByText('Enter a domain without a wildcard')).toBeVisible();
  await page.getByLabel('Domain').fill('fresh.example.com');
  await page.getByRole('button', { name: 'Create site' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'fresh.example.com' })).toBeVisible();
  await page.goto('/');
  await expect(usage).toContainText('3 of 5');
  expect(refused).toEqual([]);
});

test('a new customer starts with the first site', async ({ page, start }) => {
  await start({ role: 'customer', empty: '1' });
  const refused = refusedOn(page);
  for (const path of ['/sites', '/databases', '/backups', '/']) {
    await page.goto(path);
    await settled(page);
  }
  await expect(page.getByRole('heading', { name: 'Create your first site' })).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('main').getByRole('link', { name: 'Create site' }).last().click();
  await expect(page).toHaveURL('/sites/new');
  expect(refused).toEqual([]);
});

test('at the limit there is nothing to create, and a reason instead', async ({ page, start }) => {
  await start({ role: 'customer', full: '1' });
  for (const [path, reason] of [['/', 'limit of 2 sites'], ['/sites', 'limit of 2 sites'], ['/sites/new', 'limit of 2 sites'], ['/databases', 'limit of 2 databases']] as const) {
    await page.goto(path);
    await settled(page);
    await expect(page.getByRole('main').or(page.locator('header')).getByText(reason).first(), path).toBeVisible();
    await expect(page.getByRole('link', { name: 'Create site' }).or(page.getByRole('button', { name: /^Create (site|database)$/ })), path).toHaveCount(0);
  }
  await expectAccessible(page);
});

test('an owner invites a customer, changes the limits and disables the account', async ({ page, start }) => {
  await start();
  await page.goto('/users');
  await page.getByRole('button', { name: 'Invite a person' }).click();
  const dialog = page.getByRole('dialog').last();
  await dialog.getByLabel('Email').fill('new@example.com');
  await dialog.getByRole('radio', { name: 'Customer' }).check();
  await expect(dialog.getByLabel('Storage (GB)')).toHaveValue('10');
  await expect(dialog.getByRole('checkbox', { name: 'SSH access' })).not.toBeChecked();
  await dialog.getByLabel('Sites', { exact: true }).fill('');
  await dialog.getByLabel('Storage (GB)').fill('2.5');
  await dialog.getByRole('button', { name: 'Create link' }).click();
  await expect(dialog.getByText('Enter a whole number from 0 to 1,000.')).toBeVisible();
  await dialog.getByLabel('Sites', { exact: true }).fill('3');
  await expectAccessible(page);
  await dialog.getByRole('button', { name: 'Create link' }).click();
  await page.getByRole('dialog').getByLabel('Code from your authenticator app').fill('123456');
  await page.keyboard.press('Enter');
  await expect(dialog).toContainText('#invite-3f9c0a77');
  await page.getByRole('button', { name: 'Done' }).click();
  await expect(page.getByRole('region', { name: 'Open invitations' })).toContainText('Customer, valid until');

  const row = page.getByRole('row', { name: /Casey Customer/ });
  await expect(row).toContainText('2 of 5 sites');
  await expect(row).toContainText('4.1 GiB of 10 GiB');
  await page.getByRole('button', { name: 'Actions for Casey Customer' }).click();
  await page.getByRole('menuitem', { name: 'Change access' }).click();
  await dialog.getByLabel('Databases', { exact: true }).fill('8');
  await dialog.getByLabel('Storage (GB)').fill('2.5');
  await dialog.getByRole('checkbox', { name: 'SSH access' }).check();
  await dialog.getByRole('button', { name: 'Save access' }).click();
  await expect(row).toContainText('3 of 8 databases');
  await expect(row).toContainText('4.1 GiB of 2.5 GiB');
  await page.getByRole('button', { name: 'Actions for Casey Customer' }).click();
  await page.getByRole('menuitem', { name: 'Disable account' }).click();
  await expect(dialog).toContainText('their sites go offline');
  await dialog.getByRole('button', { name: 'Disable account' }).click();
  await expect(row).toContainText('Disabled');
  await expect(row).toContainText('3 of 8 databases');
});

test('a key can also open a shell over SSH while the feature is on', async ({ page, start }) => {
  await start({ role: 'customer' });
  await page.goto('/sites/1/sftp');
  await expect(page.getByRole('link', { name: 'SFTP & SSH' })).toBeVisible();
  await expect(page.getByText('ssh webspace@panel.example.com')).toBeVisible();
  await page.getByRole('button', { name: 'Add key' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Name').fill('Tower');
  await dialog.getByLabel('Also for a shell over SSH').check();
  await expect(dialog.getByLabel('Also for single commands and rsync')).toHaveCount(0);
  await dialog.getByLabel('Public key').fill('ssh-ed25519 AAAAtaken');
  await dialog.getByRole('button', { name: 'Add key' }).click();
  await expect(dialog.getByText('Another site has this key already')).toBeVisible();
  await expectAccessible(page);
  await dialog.getByLabel('Public key').fill('ssh-ed25519 AAAAown');
  await dialog.getByRole('button', { name: 'Add key' }).click();
  await expect(page.getByRole('row', { name: /Tower/ })).toContainText('SSH');
  await start();
  await page.goto('/sites/1/sftp');
  await page.getByRole('button', { name: 'Add key' }).click();
  await dialog.getByLabel('Name').fill('Deployer');
  await dialog.getByLabel('Also for a shell over SSH').check();
  await dialog.getByLabel('Also for single commands and rsync').check();
  await expectAccessible(page);
  await dialog.getByLabel('Public key').fill('ssh-ed25519 AAAAown');
  await dialog.getByRole('button', { name: 'Add key' }).click();
  await expect(page.getByRole('row', { name: /Deployer/ })).toContainText('Commands');
  await expect(page.getByText('rsync -a public/ webspace@')).toBeVisible();
  await start({ role: 'customer', features: 'databases' });
  await page.goto('/sites/1/sftp');
  await expect(page.getByRole('link', { name: 'SFTP keys' })).toBeVisible();
  await expect(page.getByText('ssh webspace@')).toHaveCount(0);
});
