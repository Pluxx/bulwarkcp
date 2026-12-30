import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test, useTheme, type Start } from './fixtures.ts';

const dialog = (page: Page, name: string | RegExp) => page.getByRole('dialog', { name });
const panel = (page: Page) => page.getByRole('region', { name: 'Cloud drive', exact: true });
const entry = (page: Page, name: string) => panel(page).locator(`[data-drive-entry="${name}"]`);
const left = (page: Page, name: string) => page.locator(`[data-entry="${name}"]`);
const identify = async (page: Page) => {
  await dialog(page, 'Confirm it’s you').getByLabel('Code from your authenticator app').fill('123456');
  await page.keyboard.press('Enter');
};
const narrow = async (page: Page) => expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);

/** What the page asked to copy last. Playwright can't read the body of a Request object, so the page keeps it. */
const sentCopy = (page: Page) => page.evaluate(() => (window as unknown as { copied?: object }).copied);
const keepCopies = (page: Page) =>
  page.addInitScript(() => {
    const send = window.fetch;
    window.fetch = async (input, init) => {
      if (input instanceof Request && input.url.endsWith('/copy')) Object.assign(window, { copied: await input.clone().json() });
      return send(input, init);
    };
  });

/** The panel with the drive "Private" open in it. */
async function openDrive(page: Page, start: (options?: Start) => Promise<void>, path = '/sites/1/files', options: Start = {}) {
  await start(options);
  await keepCopies(page);
  await page.goto(path);
  await settled(page);
  await page.getByRole('button', { name: 'Cloud drive' }).click();
  await expect(panel(page)).toBeFocused();
  await panel(page).getByRole('button', { name: 'Open', exact: true }).click();
  await identify(page);
  await expect(entry(page, 'Empty')).toBeFocused();
}

test('a drive is connected with an app of one’s own', async ({ page, start }) => {
  await start({ drives: 'none' });
  await page.goto('/sites/1/files');
  await settled(page);
  await page.getByRole('button', { name: 'Cloud drive' }).click();
  await expectAccessible(page);
  await panel(page).getByRole('button', { name: 'Connect a drive' }).click();
  const first = dialog(page, 'Connect a drive');
  await expect(first.getByText('Whoever takes over this server could read the whole drive.')).toBeVisible();
  await expect(first.getByText('90 days')).toBeHidden();
  await expect(first.getByLabel('Name', { exact: true })).toHaveValue('Google Drive');
  await first.getByLabel('Name', { exact: true }).fill('');
  await first.getByRole('button', { name: 'Next' }).click();
  await expect(first.getByText('Enter a name.')).toBeVisible();
  await first.getByLabel('Name', { exact: true }).fill('Mine');
  await expectAccessible(page);
  await first.getByRole('button', { name: 'Next' }).click();
  const cloud = dialog(page, 'Connect Google Drive');
  await expect(cloud.getByText('not the one for backups')).toBeVisible();
  await expect(cloud.getByText('Google ends the access after a week')).toBeHidden();
  await cloud.getByText('If Google doesn’t offer personal use').click();
  await expect(cloud.getByText('Google ends the access after a week')).toBeVisible();
  await expectAccessible(page);

  // Mistakes show at once, spaces around a pasted value go away, and going back loses nothing.
  const id = cloud.getByLabel('Client ID');
  await id.fill('GOCSPX-secret');
  await id.press('Tab');
  await expect(cloud.getByText('This is the client secret.')).toBeVisible();
  await id.fill('  123-abc.apps.googleusercontent.com ');
  await id.press('Tab');
  await expect(id).toHaveValue('123-abc.apps.googleusercontent.com');
  await expect(cloud.getByText('This is the client secret.')).toHaveCount(0);
  await cloud.getByLabel('Client secret', { exact: true }).fill('GOCSPX-secret');
  await cloud.getByRole('button', { name: 'Back' }).click();
  await expect(first.getByLabel('Name', { exact: true })).toHaveValue('Mine');
  await first.getByRole('button', { name: 'Next' }).click();
  await expect(id).toHaveValue('123-abc.apps.googleusercontent.com');
  await cloud.getByRole('button', { name: 'Next' }).click();
  await identify(page);
  const link = cloud.getByRole('link', { name: /^Open the sign-in/ });
  const state = new URL((await link.getAttribute('href'))!).searchParams.get('state');
  const address = cloud.getByLabel('Address of the page that doesn’t load');
  await address.fill(`http://127.0.0.1:53682/?state=${state}`);
  await address.press('Tab');
  await expect(cloud.getByText('This address holds no answer to the sign-in.')).toBeVisible();
  await expectAccessible(page);
  await address.fill(`127.0.0.1:53682/?state=${state}&code=4%2Fabc`);
  await cloud.getByRole('button', { name: 'Connect', exact: true }).click();
  // The drive opens by itself: the identity was confirmed a moment ago.
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(entry(page, 'Empty')).toBeFocused();
  await expect(panel(page).getByRole('button', { name: 'Drive: Mine' })).toBeVisible();
});

test('files are chosen by keyboard and copied, with questions about names and files that run', async ({ page, start }) => {
  await openDrive(page, start);
  await expect(panel(page)).toContainText('Google document');
  await expectAccessible(page);
  await entry(page, 'contact.php').focus();
  await page.keyboard.press(' ');
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('ArrowDown');
  await expect(entry(page, 'logo.svg').or(entry(page, 'README.md')).and(page.locator(':focus'))).toHaveCount(1);
  await panel(page).getByRole('checkbox', { name: 'Choose README.md' }).check();
  await panel(page).getByRole('button', { name: 'Copy to “Site files”' }).click();
  const ask = dialog(page, 'Copy to “Site files”');
  await expect(ask.getByRole('radio', { name: 'Leave them out' })).toBeChecked();
  await expect(ask.getByRole('checkbox')).not.toBeChecked();
  await expect(ask.getByText('With this choice nothing is left to copy.')).toBeVisible();
  await expect(ask.getByRole('button', { name: 'Copy', exact: true })).toBeDisabled();
  await expectAccessible(page);
  await ask.getByRole('checkbox').check();
  await ask.getByRole('button', { name: 'Copy', exact: true }).click();
  await expect.poll(() => sentCopy(page)).toEqual({ paths: ['contact.php'], folder: '.', site_id: 1, code: true });
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(left(page, 'contact.php')).toBeVisible({ timeout: 10_000 });
});

test('a folder is copied without a question, and files left out of it are no plain success', async ({ page, start }) => {
  await openDrive(page, start);
  await expect(panel(page).getByRole('status').filter({ hasText: 'Copies go to “Site files”.' })).toBeVisible();
  await panel(page).getByRole('checkbox', { name: 'Choose website' }).check();
  await panel(page).getByRole('button', { name: 'Copy to “Site files”' }).click();
  await expect.poll(() => sentCopy(page)).toEqual({ paths: ['website'], folder: '.', site_id: 1 });
  const messages = page.getByRole('region', { name: 'Messages' });
  await expect(messages.getByText('One file was left out')).toBeVisible({ timeout: 10_000 });
  await expect(messages).toContainText('open its folder in the drive and choose the file itself');
  await expect(messages).not.toContainText(': done');
});

test('replacing is a choice, and one entry goes by its menu into the open folder', async ({ page, start }) => {
  await openDrive(page, start, '/sites/1/files?path=public');
  await panel(page).getByRole('button', { name: 'Actions for logo.svg' }).click();
  await page.getByRole('menuitem', { name: 'Copy to “public”' }).click();
  await expect.poll(() => sentCopy(page)).toEqual({ paths: ['logo.svg'], folder: 'public', site_id: 1 });
  await expect(left(page, 'logo.svg')).toBeVisible({ timeout: 10_000 });

  await panel(page).getByRole('checkbox', { name: 'Choose logo.svg' }).check();
  await panel(page).getByRole('button', { name: 'Copy to “public”' }).click();
  // Only this file is asked about, so the button is the answer.
  const ask = dialog(page, 'Copy to “public”');
  await expect(ask.getByRole('radio')).toHaveCount(0);
  await ask.getByRole('button', { name: 'Replace them' }).click();
  await expect.poll(() => sentCopy(page)).toMatchObject({ paths: ['logo.svg'], overwrite: true });
});

test('dragging to the left list copies, too', async ({ page, start }) => {
  await openDrive(page, start);
  await entry(page, 'logo.svg').locator('..').dragTo(left(page, 'README.md'));
  await expect.poll(() => sentCopy(page)).toEqual({ paths: ['logo.svg'], folder: '.', site_id: 1 });
  await expect(left(page, 'logo.svg')).toBeVisible({ timeout: 10_000 });
});

test('folders: a slow answer, the way back, an empty, a very full and a missing one', async ({ page, start }) => {
  await openDrive(page, start);
  let go = () => {};
  await page.route('**/drives/1/files?path=website', async (route) => {
    await new Promise<void>((done) => (go = done));
    await route.continue();
  });
  await entry(page, 'website').click();
  await expect(panel(page).getByRole('status').filter({ hasText: 'Opening “website”. This can take a few seconds.' })).toHaveCount(1);
  go();
  await expect(entry(page, 'img')).toBeFocused();
  await page.keyboard.press('Backspace');
  await expect(entry(page, 'website')).toBeFocused();
  await entry(page, 'Empty').click();
  await expect(panel(page).getByText('This folder is empty')).toBeVisible();
  await panel(page).getByRole('navigation').getByRole('button', { name: 'Private' }).click();
  await entry(page, 'Photos of the summer party').click();
  await expect(panel(page)).toContainText('more entries than can be shown');
  await expect(panel(page)).toContainText('2 names occur more than once');
  await panel(page).getByRole('navigation').getByRole('button', { name: 'Private' }).click();
  await page.unroute('**/drives/1/files?path=website');
  await page.route('**/drives/1/files?path=website*', (route) => route.fulfill({ status: 404, json: { code: 'not_found', message: 'This folder does not exist.' } }));
  await entry(page, 'website').click();
  await panel(page).getByRole('navigation').getByRole('button', { name: 'Private' }).waitFor();
  // Read a moment ago, so it is still there until somebody asks again.
  await panel(page).getByRole('button', { name: 'Drive: Private' }).click();
  await page.getByRole('menuitem', { name: 'Read this folder again' }).click();
  await entry(page, 'img').click();
  await expect(panel(page).getByText('This folder is not in the drive any more')).toBeVisible();
  await panel(page).getByRole('button', { name: 'Open the top folder' }).click();
  await expect(entry(page, 'Empty')).toBeFocused();
});

test('a drive that closes meanwhile asks again and keeps its folder', async ({ page, start }) => {
  await openDrive(page, start);
  await page.route('**/drives/1/files?path=website', (route) => route.fulfill({ status: 409, json: { code: 'drive_closed', message: 'Open the drive first.' } }));
  await entry(page, 'website').click();
  await expect(panel(page).getByRole('heading', { name: '“Private” is closed' })).toBeVisible();
  await expectAccessible(page);
  await page.unroute('**/drives/1/files?path=website');
  await panel(page).getByRole('button', { name: 'Open', exact: true }).click();
  await expect(entry(page, 'index.html')).toBeVisible();
});

test('with two drives one opens as well, and it is there again next time', async ({ page, start }) => {
  await openDrive(page, start, '/sites/1/files', { drives: 'two' });
  await panel(page).getByRole('button', { name: 'Make this side wider' }).click();
  await page.reload();
  await settled(page);
  await page.getByRole('button', { name: 'Cloud drive' }).click();
  await expect(entry(page, 'Empty')).toBeVisible();
  await expect(panel(page).getByRole('button', { name: 'Make this side narrower' })).toBeVisible();
});

test('too many folders at once: one sentence and a way on', async ({ page, start }) => {
  await openDrive(page, start);
  await page.route('**/drives/1/files?path=website', (route) => route.fulfill({ status: 429, json: { code: 'too_many', message: 'Other folders of your drives are being opened. Wait a moment.' } }));
  await entry(page, 'website').click();
  await expect(panel(page).getByRole('alert')).toContainText('Wait a moment.');
  await page.unroute('**/drives/1/files?path=website');
  await panel(page).getByRole('button', { name: 'Try again' }).click();
  await expect(entry(page, 'index.html')).toBeVisible();
});

test('several drives: the one without access is connected again', async ({ page, start }) => {
  await start({ drives: 'two' });
  await page.goto('/sites/1/files');
  await settled(page);
  await page.getByRole('button', { name: 'Cloud drive' }).click();
  await panel(page).getByRole('button', { name: 'Drive: Private' }).click();
  await page.getByRole('menuitemradio', { name: 'Work (OneDrive)' }).click();
  await expect(panel(page).getByRole('heading', { name: 'The access has ended' })).toBeVisible();
  await panel(page).getByRole('button', { name: 'Connect again' }).click();
  await expect(dialog(page, 'Connect OneDrive')).toContainText('needs an Azure account');
});

test('a phone shows one side at a time, and closing gives the focus back', async ({ page, start }) => {
  await page.setViewportSize({ width: 360, height: 740 });
  await openDrive(page, start);
  await narrow(page);
  await expect(left(page, 'README.md')).toBeHidden();
  await expectAccessible(page);
  await page.getByRole('group', { name: 'Side' }).getByRole('button', { name: 'Site files' }).click();
  await expect(left(page, 'README.md')).toBeVisible();
  await expect(panel(page)).toBeHidden();
  await narrow(page);
  await page.getByRole('group', { name: 'Side' }).getByRole('button', { name: 'Cloud drive' }).click();
  // After copying, one step leads back to the files.
  await panel(page).getByRole('checkbox', { name: 'Choose logo.svg' }).check();
  await narrow(page);
  await panel(page).getByRole('button', { name: 'Copy to “Site files”' }).click();
  await page.getByRole('button', { name: 'Show the files' }).click({ timeout: 10_000 });
  await expect(left(page, 'logo.svg')).toBeVisible();
  await page.getByRole('group', { name: 'Side' }).getByRole('button', { name: 'Cloud drive' }).click();
  await panel(page).getByRole('button', { name: 'Close the cloud drive' }).click();
  await expect(page.getByRole('button', { name: 'Cloud drive' })).toBeFocused();
});

test('a workspace says that its agent reads along', async ({ page, start }) => {
  await openDrive(page, start, '/coding/1/files');
  await expect(panel(page)).toContainText('A coding agent in this workspace can read what you copy.');
  await panel(page).getByRole('checkbox', { name: 'Choose AGENTS.md' }).check();
  await panel(page).getByRole('button', { name: 'Copy to “Projects”' }).click();
  const ask = dialog(page, 'Copy to “Projects”');
  await expect(ask).toContainText('A coding agent takes instructions from these files: AGENTS.md.');
  await ask.getByRole('button', { name: 'Copy anyway' }).click();
  await expect.poll(() => sentCopy(page)).toEqual({ paths: ['AGENTS.md'], folder: '.', workspace_id: 1, code: true });
  await expect(left(page, 'AGENTS.md')).toBeVisible({ timeout: 10_000 });
});

for (const [who, options] of [['switched off', { features: 'databases' }], ['a customer', { role: 'customer' }]] as [string, Start][]) {
  test(`${who}: nothing shows and nothing is asked for`, async ({ page, start }) => {
    const calls: string[] = [];
    page.on('request', (request) => /\/api\/drives|DrivePanel/.test(request.url()) && calls.push(request.url()));
    await start(options);
    await page.goto('/sites/1/files');
    await settled(page);
    await expect(page.getByRole('button', { name: 'Upload', exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: 'Cloud drive' })).toHaveCount(0);
    await page.goto('/account');
    await settled(page);
    await expect(page.getByRole('link', { name: 'Cloud drives' })).toHaveCount(0);
    expect(calls).toEqual([]);
  });
}

for (const theme of ['light', 'dark'] as const) {
  test(`own drives and those of others, ${theme}`, async ({ page, start }) => {
    await start({ drives: 'two' });
    await useTheme(page, theme);
    await page.goto('/account/drives');
    await settled(page);
    await expectAccessible(page);
    await page.setViewportSize({ width: 360, height: 740 });
    await narrow(page);
    await page.getByRole('button', { name: 'Disconnect Work' }).click();
    await dialog(page, 'Disconnect the drive “Work”?').getByRole('button', { name: 'Disconnect drive' }).click();
    await expect(page.getByRole('link', { name: /^Apps with access to your account/ })).toBeVisible();
    await expect(page.getByRole('row')).toHaveCount(2);

    await page.goto('/users');
    await settled(page);
    const people = page.getByRole('region', { name: 'Connected cloud drives' });
    await expect(people.getByRole('listitem')).toHaveCount(2);
    await expect(people).not.toContainText('Private');
    await narrow(page);
    await expectAccessible(page);
    await people.getByRole('button', { name: /^Disconnect OneDrive of/ }).click();
    await page.getByRole('dialog').getByRole('button', { name: 'Disconnect drive' }).click();
    await expect(people.getByRole('listitem')).toHaveCount(1);
  });
}
