import type { Page } from '@playwright/test';
import { expect, settled, test } from './fixtures.ts';

const dialog = (page: Page) => page.getByRole('dialog').last();
/** A call from outside this page, as another tab or person would make it. */
async function elsewhere(page: Page, method: 'put' | 'post', path: string, data: object) {
  const { request } = page.context();
  const { csrf } = await (await request.get('/api/session')).json();
  const response = await request[method](`/api${path}`, { headers: { 'X-CSRF-Token': csrf }, data });
  expect(response.ok()).toBe(true);
}
const get = async (page: Page, path: string) => (await page.context().request.get(`/api${path}`)).json();
async function budgetElsewhere(page: Page, budget_cents: number) {
  const { enabled, provider, model, small_model, files, summary, consent } = await get(page, '/ai/settings');
  await elsewhere(page, 'put', '/ai/settings', { enabled, provider, model, small_model, files, summary, consent, budget_cents });
}
const confirmIdentity = (page: Page) => elsewhere(page, 'post', '/reauth', { code: '123456' });

test('another person signs in in another tab: nothing is done in their name and nothing stays on screen', async ({ page, start }) => {
  await start();
  await page.goto('/sites/1/settings');
  await page.getByLabel('Domains of this site').fill('shop.example.com\nmine.example.com');
  await elsewhere(page, 'post', '/login', { email: 'dev@example.com', password: 'a long passphrase' });
  await elsewhere(page, 'post', '/login/totp', { code: '123456' });
  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect(page).toHaveURL('/');
  await settled(page);
  await expect(page.getByRole('link', { name: 'Users', exact: true })).toHaveCount(0);
  expect((await get(page, '/sites/1')).config.domains).toEqual(['shop.example.com']);
  expect(await page.evaluate(() => sessionStorage.getItem('bcp.user'))).toBe('2');
});

test('a new file never empties one that the list does not show', async ({ page, start }) => {
  await start();
  await page.goto('/sites/1/files');
  await settled(page);
  await elsewhere(page, 'put', '/sites/1/files/content', { path: 'late.txt', text: 'theirs' });
  await page.getByRole('button', { name: 'New', exact: true }).click();
  await page.getByRole('menuitem', { name: 'New file' }).click();
  await dialog(page).getByLabel('Name').fill('late.txt');
  await page.keyboard.press('Enter');
  await expect(dialog(page).getByText('exists here already')).toBeVisible();
  expect((await get(page, '/sites/1/files/content?path=late.txt')).text).toBe('theirs');
  await dialog(page).getByLabel('Name').fill('mine.txt');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/edit=mine\.txt/);
  await page.goBack();
  await expect(page.locator('[data-entry="mine.txt"]')).toBeVisible();
  expect((await get(page, '/sites/1/files/content?path=mine.txt')).text).toBe('');
});

test('a dialog keeps its folder when "Back" changes the list behind it', async ({ page, start }) => {
  await start();
  await page.goto('/sites/1/files');
  await page.getByRole('link', { name: 'public', exact: true }).click();
  await expect(page.locator('[data-entry="images"]')).toBeVisible();
  await page.getByRole('button', { name: 'New', exact: true }).click();
  await page.getByRole('menuitem', { name: 'New folder' }).click();
  await dialog(page).getByLabel('Name').fill('inside');
  await page.goBack();
  await expect(page.locator('[data-entry="README.md"]')).toBeAttached();
  await dialog(page).getByRole('button', { name: 'Create folder' }).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
  const names = async (path: string) => (await get(page, `/sites/1/files?path=${path}`)).entries.map(({ name }: { name: string }) => name);
  expect(await names('public')).toContain('inside');
  expect(await names('.')).not.toContain('inside');
});

test('stack settings: ask before they are lost and tell about changes made elsewhere', async ({ page, start }) => {
  await start();
  await page.goto('/docker/2?tab=settings');
  await settled(page);
  await page.getByRole('button', { name: 'Add variable' }).click();
  await page.getByLabel('Name of variable 1').fill('TOKEN');
  await page.getByRole('link', { name: 'Logs', exact: true }).click();
  await expect(dialog(page)).toContainText('Leave without saving?');
  await dialog(page).getByRole('button', { name: 'Cancel' }).click();
  await expect(page.getByLabel('Name of variable 1')).toHaveValue('TOKEN');
  const { name, limits, ports } = await get(page, '/stacks/2');
  await confirmIdentity(page);
  await elsewhere(page, 'put', '/stacks/2', { name, limits: { ...limits, memory_mb: 777 }, ports });
  await expect(page.getByText('were changed elsewhere')).toBeVisible();
  await page.getByRole('button', { name: 'Load the current settings' }).click();
  await expect(page.getByLabel(/^Memory/)).toHaveValue('777');
  await expect(page.getByLabel('Name of variable 1')).toHaveCount(0);
});

test('settings: only what was changed here is saved', async ({ page, start }) => {
  await start();
  await confirmIdentity(page);
  await page.goto('/settings?tab=certificates');
  await settled(page);
  await elsewhere(page, 'put', '/settings', { ...(await get(page, '/settings')), report: 'daily', acme_staging: true });
  await page.getByLabel('Contact for certificates').fill('ops@example.com');
  await page.getByRole('button', { name: 'Save settings' }).click();
  await expect(page.getByText('Settings saved')).toBeVisible();
  expect(await get(page, '/settings')).toMatchObject({ acme_email: 'ops@example.com', report: 'daily', acme_staging: true });
});

test('AI settings: a change made elsewhere is not overwritten without a warning', async ({ page, start }) => {
  await start();
  await page.goto('/agents/settings');
  await settled(page);
  await confirmIdentity(page);
  await page.getByLabel('Read files of sites').check();
  await budgetElsewhere(page, 5000);
  await expect(page.getByText('were changed elsewhere')).toBeVisible();
  expect(await get(page, '/ai/settings')).toMatchObject({ files: false, budget_cents: 5000 });
  await page.getByRole('button', { name: 'Load the current settings' }).click();
  await expect(page.getByLabel('Budget per month in US dollars')).toHaveValue('50');
});

test('AI settings: saving keeps what changed elsewhere, even if no event told of it', async ({ page, start }) => {
  await start();
  await confirmIdentity(page);
  // Playwright can't stop requests of a shared worker. Without one the page opens the stream itself.
  await page.addInitScript(() => Reflect.deleteProperty(window, 'SharedWorker'));
  await page.route('**/api/events*', (route) => route.abort());
  await page.goto('/agents/settings');
  await settled(page);
  const budget = page.getByLabel('Budget per month in US dollars');
  await budgetElsewhere(page, 5000);
  await page.getByRole('button', { name: 'Save settings' }).click();
  await expect(page.getByText('Settings saved')).toBeVisible();
  await expect(budget).toHaveValue('50');
  await budgetElsewhere(page, 7000);
  await page.getByLabel('Read files of sites').check();
  await page.getByRole('button', { name: 'Save settings' }).click();
  await expect(page.getByText('were changed elsewhere')).toBeVisible();
  await page.getByRole('button', { name: 'Save settings' }).click();
  await expect.poll(async () => (await get(page, '/ai/settings')).files).toBe(true);
  expect((await get(page, '/ai/settings')).budget_cents).toBe(7000);
});

test('a secret shown once is not lost to Escape', async ({ page, start }) => {
  await start();
  await page.goto('/account/tokens');
  await page.getByRole('button', { name: 'Create token' }).first().click();
  await dialog(page).getByLabel('Name').fill('Deploy script');
  await dialog(page).getByRole('button', { name: 'Create token' }).click();
  await dialog(page).getByLabel('Code from your authenticator app').fill('123456');
  await page.keyboard.press('Enter');
  const secret = page.getByText('bcp_9f2c7a41d0e84b6fa35c1d7be2084f96');
  await expect(secret).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(dialog(page)).toContainText('Close without copying?');
  await dialog(page).getByRole('button', { name: 'Cancel' }).click();
  await expect(secret).toBeVisible();
  await page.keyboard.press('Escape');
  await dialog(page).getByRole('button', { name: 'Close anyway' }).click();
  await expect(secret).toHaveCount(0);
});

test('a change of a site in the trash asks for the word that the server wants', async ({ page, start }) => {
  await start();
  await page.route('**/api/sites', async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: (await response.json()).filter(({ name }: { name: string }) => name !== 'legacy') });
  });
  await page.goto('/agents?change=3');
  await dialog(page).getByRole('button', { name: 'Approve and run' }).click();
  await expect(dialog(page).getByLabel('Type “legacy” to confirm')).toBeVisible();
});

test('the overview of a site shows the traffic of the last hours', async ({ page, start }) => {
  await start();
  await page.goto('/sites/1');
  const traffic = page.getByRole('region', { name: 'Traffic, last 24 hours' });
  await expect(traffic.getByText('Average answer time')).toBeVisible();
  await expect(traffic.getByText('All domains, counted by whole days')).toBeVisible();
});

test('a job offers to cancel only while the server allows it', async ({ page, start }) => {
  await start();
  await page.goto('/jobs');
  const open = () => page.getByRole('button', { name: 'Remove what copying left in shopstaging' }).click();
  await open();
  await expect(page.getByRole('button', { name: 'Cancel job' })).toBeVisible();
  await page.route('**/api/jobs/42', async (route) => {
    const response = await route.fetch();
    const { job, log } = await response.json();
    await route.fulfill({ response, json: { job: { ...job, cancelable: false }, log } });
  });
  await page.reload();
  await open();
  await expect(page.getByRole('heading', { name: 'Remove what copying left in shopstaging' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Cancel job' })).toHaveCount(0);
});

test('settings follow a change made elsewhere until somebody edits them', async ({ page, start }) => {
  await start();
  await confirmIdentity(page);
  await page.goto('/settings?tab=certificates');
  await settled(page);
  const email = page.getByLabel('Contact for certificates');
  await elsewhere(page, 'put', '/settings', { ...(await get(page, '/settings')), acme_email: 'theirs@example.com' });
  await expect(email).toHaveValue('theirs@example.com');
  await email.fill('mine@example.com');
  const read = page.waitForResponse((response) => response.url().endsWith('/api/settings') && response.request().method() === 'GET');
  await elsewhere(page, 'put', '/settings', { ...(await get(page, '/settings')), acme_email: 'later@example.com' });
  await read;
  await settled(page);
  await expect(email).toHaveValue('mine@example.com');
});

test('a Compose file of one\'s own asks for the identity, then the change goes through', async ({ page, start }) => {
  await start();
  await page.goto('/docker/1?tab=settings');
  await page.getByRole('button', { name: 'Edit the Compose file' }).click();
  await page.getByRole('button', { name: 'Save and restart' }).click();
  await dialog(page).getByLabel('Code from your authenticator app').fill('123456');
  await page.keyboard.press('Enter');
  await expect.poll(async () => (await get(page, '/stacks/1')).recipe).toBe('');
});

test('the plan of the updates is stored and shown', async ({ page, start }) => {
  await start();
  await confirmIdentity(page);
  await page.goto('/system/updates');
  const hour = page.getByLabel('Not before');
  await hour.selectOption('02:00');
  const save = page.locator('form').filter({ has: hour }).getByRole('button', { name: 'Save', exact: true });
  await save.click();
  await expect(page.getByText('Saved', { exact: true })).toBeVisible();
  await expect(save).toHaveCount(0);
  await page.getByRole('link', { name: 'Services', exact: true }).click();
  await page.getByRole('link', { name: 'Updates', exact: true }).click();
  await expect(hour).toHaveValue('2');
});

test('a fix can be started again only when its job is over', async ({ page, start }) => {
  await start();
  await confirmIdentity(page);
  await page.goto('/security');
  const fix = page.getByRole('button', { name: 'Install fail2ban' });
  await fix.click();
  await expect(page.getByRole('complementary', { name: 'Jobs' })).toBeVisible();
  await expect(fix).toBeDisabled();
  await expect(fix).toBeEnabled({ timeout: 10_000 });
});

test('what is typed while the settings are saved stays', async ({ page, start }) => {
  await start();
  await page.goto('/sites/1/settings');
  const domains = page.getByLabel('Domains of this site');
  await domains.fill('shop.example.com\nfirst.example.com');
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route('**/api/sites/1', async (route) => {
    if (route.request().method() === 'PUT') await held;
    await route.continue();
  });
  await page.getByRole('button', { name: 'Save changes' }).click();
  await domains.fill('shop.example.com\nfirst.example.com\nsecond.example.com');
  const saved = page.waitForResponse((response) => response.request().method() === 'PUT');
  release();
  await saved;
  await expect.poll(async () => (await get(page, '/sites/1')).config.domains).toEqual(['shop.example.com', 'first.example.com']);
  await expect(page.getByRole('button', { name: 'Save changes' })).toBeEnabled();
  await expect(domains).toHaveValue(/second\.example\.com/);
});

test('a password that is shown once stays when the session ends in another tab', async ({ page, start }) => {
  await start();
  await page.goto('/backups/targets');
  await page.getByRole('button', { name: 'Add target' }).click();
  await dialog(page).getByLabel('Name', { exact: true }).fill('Offsite');
  await dialog(page).getByLabel('Address').fill('https://s3.example.net/offsite');
  await dialog(page).getByLabel('Access key ID').fill('AK');
  await dialog(page).getByLabel('Secret access key', { exact: true }).fill('SK');
  await confirmIdentity(page);
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route('**/api/backup-targets', async (route) => {
    if (route.request().method() === 'GET') await held;
    await route.continue();
  });
  await dialog(page).getByRole('button', { name: 'Add target' }).click();
  const once = page.getByRole('dialog', { name: 'Store this password now' });
  await expect(once).toBeVisible();
  await elsewhere(page, 'post', '/logout', {});
  const noticed = page.waitForResponse('**/api/session');
  release(); // the list of targets now gets the answer that nobody is signed in
  expect((await (await noticed).json()).state).toBe('anonymous');
  await expect(once).toBeVisible();
  await once.getByRole('checkbox').check();
  await once.getByRole('button', { name: 'Done' }).click();
  await expect(page).toHaveURL(/login/);
});

test('deleting for good names what goes', async ({ page, start }) => {
  await start();
  await page.goto('/sites/1/files');
  await settled(page);
  await page.locator('[data-entry="README.md"]').focus();
  await page.keyboard.press('Shift+Delete');
  await expect(dialog(page).getByText('Delete “README.md” for good?')).toBeVisible();
});
