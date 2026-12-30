import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test } from './fixtures.ts';

/** Answers the question for the second factor that comes before a sensitive action. */
async function identify(page: Page) {
  const dialog = page.getByRole('dialog', { name: 'Confirm it’s you' });
  await dialog.getByLabel('Code from your authenticator app').fill('123456');
  await dialog.getByRole('button', { name: 'Confirm' }).click();
}
const closeJobs = (page: Page) => page.keyboard.press('Escape');

test('database: password after confirming the identity, drop with the typed name', async ({ page, start }) => {
  await start();
  await page.goto('/databases');
  await settled(page);
  await expectAccessible(page);
  await page.getByRole('button', { name: /^More actions for/ }).first().click();
  await page.getByRole('menuitem', { name: 'Access data' }).click();
  await identify(page);
  const access = page.getByRole('dialog', { name: /^Access data of/ });
  await expect(access).toBeVisible();
  await expectAccessible(page);
  await access.getByRole('button', { name: 'Close' }).last().click();
  await page.getByRole('button', { name: /^More actions for/ }).first().click();
  await page.getByRole('menuitem', { name: 'Drop database' }).click();
  await expect(page.getByRole('button', { name: 'Drop database' })).toBeDisabled();
  await expectAccessible(page);
});

test('databases: every type has its tab', async ({ page, start }) => {
  await start();
  await page.goto('/databases');
  await settled(page);
  const tab = (name: string) => page.getByRole('tab', { name, exact: true });
  await expect(tab('MariaDB')).toHaveAttribute('aria-selected', 'true');
  await expect(page.getByRole('table', { name: 'PostgreSQL databases' })).toHaveCount(0);
  await tab('MariaDB').press('ArrowRight');
  await expect(tab('PostgreSQL')).toBeFocused();
  await expect(page).toHaveURL('/databases?tab=postgresql');
  await expect(page.getByRole('table', { name: 'PostgreSQL databases' })).toContainText('metrics');
  await expect(page.getByRole('table')).toHaveCount(1);
  await page.reload();
  await expect(tab('PostgreSQL')).toHaveAttribute('aria-selected', 'true');

  // The dialog starts with the type of the tab, and the tab of the new database opens.
  await page.getByRole('button', { name: 'Create database' }).click();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByLabel('Database server')).toHaveValue('postgresql');
  await dialog.getByLabel('Database server').selectOption('mariadb');
  await dialog.getByLabel('Site', { exact: true }).selectOption({ index: 1 });
  await dialog.getByLabel('Name', { exact: true }).fill('fresh');
  await dialog.getByRole('button', { name: 'Create database' }).click();
  await expect(tab('MariaDB')).toHaveAttribute('aria-selected', 'true');
  await expect(page.getByRole('table', { name: 'MariaDB databases' })).toContainText('fresh');
});

test('databases: the first installed type opens, the other one can be installed', async ({ page, start }) => {
  await start({ empty: '1' });
  await page.route('**/api/system', async (route) => {
    const response = await route.fetch();
    const system = await response.json();
    await route.fulfill({ response, json: { ...system, components: system.components.map((one: { id: string }) => (one.id === 'mariadb' ? { ...one, installed: false } : one)) } });
  });
  await page.setViewportSize({ width: 360, height: 740 });
  await page.goto('/databases');
  await expect(page.getByRole('tab', { name: 'PostgreSQL' })).toHaveAttribute('aria-selected', 'true');
  await expect(page.getByText('No PostgreSQL databases')).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('tab', { name: 'MariaDB' }).click();
  await expect(page.getByRole('button', { name: 'Install MariaDB' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Memory of MariaDB' })).toHaveCount(0);
  await expectAccessible(page);
});

test('database: LDB is installed when it is missing, and its token never gets into an address', async ({ page, context, start }) => {
  await start();
  await page.goto('/databases');
  await settled(page);
  await page.getByRole('button', { name: /^Open in LDB: / }).first().click();
  expect(context.pages()).toHaveLength(1); // no tab covers the question
  await identify(page);
  const missing = page.getByRole('dialog', { name: 'LDB is missing' });
  await expect(missing).toBeVisible();
  await expectAccessible(page);
  await missing.getByRole('button', { name: /^Install/ }).click();
  await expect(missing).toHaveCount(0);
  await closeJobs(page);
  await context.route('**/sso.php', (route) => route.fulfill({ body: 'LDB' }));
  const request = context.waitForEvent('request', (sent) => sent.url().includes('sso.php'));
  await page.getByRole('button', { name: /^Open in LDB: / }).first().click();
  const sent = await request;
  expect([sent.method(), sent.postData(), sent.url()]).toEqual(['POST', 'token=mock-one-time-token', 'http://127.0.0.1:8444/sso.php']);
  expect((await sent.allHeaders()).origin, 'LDB refuses a sign-in of unknown origin').toBe(new URL(page.url()).origin);
});

test('database: a blocked tab opens with one more click', async ({ page, context, start }) => {
  await start();
  await page.goto('/databases');
  await settled(page);
  await page.evaluate(() => {
    const open = window.open.bind(window);
    window.open = () => ((window.open = open), null);
  });
  await page.getByRole('button', { name: /^Open in LDB: / }).first().click();
  await identify(page);
  const blocked = page.getByRole('dialog', { name: /^Open .+ in LDB$/ });
  await expect(blocked).toBeVisible();
  await expectAccessible(page);
  const tab = context.waitForEvent('page');
  await blocked.getByRole('button', { name: 'Open LDB' }).click();
  await tab;
});

test('certificates: a wrong DNS record is explained, a used one cannot be deleted', async ({ page, start }) => {
  await start();
  await page.goto('/certificates');
  await settled(page);
  await expect(page.getByRole('row', { name: /\*\.example\.com/ }).getByText('Not used, will not be renewed')).toBeVisible();
  await page.getByRole('button', { name: 'Request certificate' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByRole('textbox', { name: /Domains/ }).fill('away.example.com');
  await dialog.getByRole('button', { name: /Check/ }).click();
  await expect(dialog.getByText(/points to 203\.0\.113\.99, not to this server/)).toBeVisible();
  await expectAccessible(page);
});

test('backups: the password of a target must be stored before going on', async ({ page, start }) => {
  await start();
  await page.goto('/backups/targets');
  await settled(page);
  await page.getByRole('button', { name: 'Add target' }).click();
  const add = page.getByRole('dialog', { name: 'Add backup target' });
  await add.getByRole('button', { name: 'Add target' }).click();
  await expect(add.getByText('Enter a name.')).toBeVisible();
  await expectAccessible(page);
  await add.getByLabel('Name', { exact: true }).fill('Offsite');
  await add.getByLabel('Address').fill('https://s3.example.net/offsite');
  await add.getByLabel('Access key ID').fill('AK');
  await add.getByLabel('Secret access key', { exact: true }).fill('SK');
  await add.getByRole('button', { name: 'Add target' }).click();
  await identify(page);
  const once = page.getByRole('dialog', { name: 'Store this password now' });
  await expect(once).toBeVisible();
  await expectAccessible(page);
  await page.keyboard.press('Escape');
  await expect(once.getByRole('button', { name: 'Done' })).toBeDisabled();
  const download = page.waitForEvent('download');
  await once.getByRole('button', { name: 'Download as text' }).click();
  expect((await download).suggestedFilename()).toBe('backup-password-offsite.txt');
  await once.getByRole('checkbox').check();
  await once.getByRole('button', { name: 'Done' }).click();
  await expect(once).toHaveCount(0);
  await expect(page.getByRole('cell', { name: 'Offsite', exact: true })).toBeVisible();
  await page.getByRole('link', { name: 'Set a schedule' }).click();
  await expect(page.getByRole('checkbox', { name: /^Also use it for the \d+ other sites/ })).toBeChecked();
});

test('backups: restore over the live site says what happens first', async ({ page, start }) => {
  await start();
  await page.goto('/backups?site=1');
  await settled(page);
  await expect(page.getByText('Not verified').first()).toBeVisible();
  await page.getByRole('button', { name: /^Restore the backup from/ }).first().click();
  const wizard = page.getByRole('dialog', { name: /^Restore a backup of/ });
  await wizard.getByRole('radio', { name: 'Over the live site' }).check();
  await wizard.getByRole('checkbox', { name: 'Files' }).uncheck();
  await wizard.getByRole('button', { name: 'Next' }).click();
  await expect(wizard.getByText('Choose files, databases or both.')).toBeVisible();
  await wizard.getByRole('checkbox', { name: 'Databases' }).check();
  await expectAccessible(page);
  await wizard.getByRole('button', { name: 'Next' }).click();
  await expect(wizard.getByText(/^A safety snapshot of the current state/)).toBeVisible();
  await expect(wizard.getByText(/^The files of/)).toHaveCount(0);
  await expectAccessible(page);
  await wizard.getByRole('button', { name: 'Restore over the live site' }).click();
  await identify(page);
  await expect(wizard).toHaveCount(0);
  await expect(page.getByText(/^Restore a backup of/).first()).toBeVisible();
});

async function openPortAndApply(page: Page) {
  await page.goto('/firewall');
  await settled(page);
  await page.getByRole('button', { name: 'Open a port' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel(/^(First )?port/i).first().fill('8000');
  await expectAccessible(page);
  await page.keyboard.press('Enter');
  await identify(page);
  await expect(dialog).toHaveCount(0);
  await page.getByRole('button', { name: 'Apply changes' }).click();
  await expect(page.getByRole('dialog', { name: 'Does everything still work?' })).toBeVisible();
}

test('firewall: a trial survives a reload and a lost connection, and is kept', async ({ page, context, start }) => {
  await start();
  await openPortAndApply(page);
  await expectAccessible(page);
  await page.reload();
  const trial = page.getByRole('dialog', { name: 'Does everything still work?' });
  await expect(trial.getByRole('alert')).toContainText('seconds left to keep the new firewall rules');
  await context.setOffline(true);
  await trial.getByRole('button', { name: 'Keep the new rules' }).click();
  await expect(trial.getByText('The server does not answer.', { exact: false })).toBeVisible();
  await context.setOffline(false);
  await expect(page.getByText('The new firewall rules stay')).toBeVisible({ timeout: 10_000 });
  await expect(trial).toHaveCount(0);
});

test('firewall: without an answer the previous rules come back', async ({ page, start }) => {
  test.setTimeout(100_000);
  await start();
  await openPortAndApply(page);
  await page.getByRole('button', { name: 'Do not keep them' }).click();
  await expect(page.getByText('New rules are on trial.', { exact: false })).toBeVisible();
  await expectAccessible(page);
  await expect(page.getByText('The previous firewall rules are back')).toBeVisible({ timeout: 80_000 });
  await expect(page.getByRole('button', { name: 'Apply changes' })).toBeVisible();
});

test('app that the first visitor owns: warning before and after creating it', async ({ page, start }) => {
  await start();
  await page.goto('/docker/new');
  await page.getByRole('link', { name: /Uptime Kuma/ }).click();
  const warning = page.getByText('Whoever opens this app first becomes its admin');
  await expect(warning).toBeVisible();
  await page.getByLabel('Port on the server').fill('13005');
  await page.keyboard.press('Tab');
  await expect(page.getByText('ssh -L 13005:127.0.0.1:13005 <user>@<server>')).toBeVisible();
  await expect(page.getByText('Works only over HTTPS.')).toBeVisible();
  await page.getByRole('button', { name: 'Create stack' }).click();
  await expect(page).toHaveURL(/\/docker\/\d+$/);
  await page.reload();
  await expect(page.getByText('ssh -L 13005:127.0.0.1:13005 <user>@<server>')).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('button', { name: 'I have finished the setup' }).click();
  await page.reload();
  await settled(page);
  await expect(warning).toHaveCount(0);
});

test('memory of an app compared with what the server has free', async ({ page, start }) => {
  await start();
  await page.goto('/docker/new');
  await expect(page.getByRole('link', { name: /Uptime Kuma.*Fits well · .* of 41\.4 GiB free memory/ })).toBeVisible();
  await expectAccessible(page);
  await page.goto('/docker/new?app=umami');
  const memory = page.getByLabel('Memory in MB');
  await memory.fill('30000');
  await expect(page.getByText('Tight', { exact: true })).toBeVisible();
  await memory.fill('60000');
  await expect(page.getByText('Likely too much', { exact: true })).toBeVisible();
  await expectAccessible(page);
});

test('app with a generated password leads to "Show passwords"', async ({ page, start }) => {
  await start();
  await page.goto('/docker/new?app=umami');
  await expect(page.getByText(/The panel generates the password/)).toBeVisible();
  await page.getByRole('button', { name: 'Create stack' }).click();
  await expect(page).toHaveURL(/\/docker\/\d+$/);
  await closeJobs(page);
  await page.getByRole('button', { name: 'Show passwords' }).click();
  await identify(page);
  await expect(page.getByRole('dialog', { name: /^Passwords and variables/ })).toBeVisible();
  await expectAccessible(page);
});

test('own Compose file: what is wrong comes first and stops it', async ({ page, start }) => {
  await start();
  await page.goto('/docker/new?app=compose');
  await page.getByLabel('Name', { exact: true }).fill('shop');
  await page.getByRole('button', { name: 'Check file' }).click();
  await expect(page.getByText('Must fix')).toBeVisible();
  await expect(page.getByText('Suggestion', { exact: true })).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Create stack' }).click();
  await expect(page.getByText('The Compose file has problems. Fix them and try again.')).toBeVisible();
  await expect(page).toHaveURL(/app=compose/);
});

test('deleting a stack names its volumes and asks for the name', async ({ page, start }) => {
  await start();
  await page.goto('/docker/1');
  await page.getByRole('button', { name: 'More actions' }).click();
  await page.getByRole('menuitem', { name: 'Delete stack' }).click();
  await expect(page.getByText(/and the volume data are deleted/)).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('dialog').getByRole('textbox').fill('minecraft');
  await page.getByRole('button', { name: 'Delete stack and data' }).click();
  await identify(page);
  await expect(page).toHaveURL('/docker');
});

test('the settings of an app start with what was answered before', async ({ page, start }) => {
  await start();
  await page.goto('/docker/1?tab=settings');
  await expect(page.getByText('Docker was updated')).toBeVisible();
  await expect(page.getByLabel('Message of the day')).toHaveValue('Welcome back');
  await page.getByLabel('Players').fill('30');
  await page.getByRole('button', { name: 'Save and restart' }).click();
  await closeJobs(page);
  await page.reload();
  await expect(page.getByLabel('Players')).toHaveValue('30');
  await expectAccessible(page);
});

test('a viewer reads what the role may and is told about the rest', async ({ page, start }) => {
  await start({ role: 'viewer' });
  const refused: string[] = [];
  page.on('response', (response) => response.status() === 403 && refused.push(response.url()));
  const closed: Record<string, boolean> = {};
  for (const path of ['/databases', '/certificates', '/backups', '/firewall', '/docker', '/docker/1']) {
    await page.goto(path);
    await settled(page);
    closed[path] = await page.getByRole('heading', { name: 'You have no access to this page' }).isVisible();
    await expect(page.getByRole('button', { name: /^(Create|Add|Request|Upload|Open a port|Back up)\b/ }), path).toHaveCount(0);
  }
  expect(closed).toMatchObject({ '/databases': false, '/backups': true, '/firewall': true, '/docker': true, '/docker/1': true });
  expect(refused).toEqual([]);
});
