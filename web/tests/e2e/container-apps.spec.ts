import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test, useTheme, type Start } from './fixtures.ts';

async function identify(page: Page) {
  const dialog = page.getByRole('dialog', { name: 'Confirm it’s you' });
  await dialog.getByLabel('Code from your authenticator app').fill('123456');
  await dialog.getByRole('button', { name: 'Confirm' }).click();
  await expect(dialog).toBeHidden(); // else Escape would still take the action back
}
const row = (page: Page, number: number) => page.getByRole('region', { name: 'Releases' }).getByRole('listitem').filter({ hasText: `Release ${number}` });
const closeJobs = (page: Page) => page.keyboard.press('Escape');
/** What the server holds of the app whose page is open. */
async function stored(page: Page) {
  const [, id] = /\/sites\/(\d+)/.exec(page.url())!;
  return (await page.context().request.get(`/api/sites/${id}/container-app`)).json();
}

test('create an app from an image', async ({ page, start }) => {
  await start({ apps: 'ready' });
  await page.goto('/sites/new');
  await page.getByRole('radio', { name: 'Go application' }).check();
  await expect(page.getByRole('button', { name: 'Create app' })).toBeVisible();
  await page.keyboard.press('Enter');
  await expect(page.getByLabel('Domains')).toBeFocused();
  await expect(page.getByText('Enter an image with a tag or a digest', { exact: false })).toBeVisible();
  await page.getByLabel('Domains').fill('https://hello.example.com/');
  await expect(page.getByLabel('Name', { exact: true })).toHaveValue('hello');
  await page.getByLabel('Image', { exact: true }).fill('localhost/app:1');
  await page.getByText('Start and variables').click();
  await page.getByRole('button', { name: 'Add variable' }).click();
  await page.getByLabel('Name of variable 1').fill('TOKEN');
  await page.getByLabel('Value of TOKEN').fill('s3cret');
  await page.getByRole('button', { name: 'Create app' }).click();
  await expect(page.getByText('Use an image of a registry on the internet.')).toBeVisible();
  await page.getByLabel('Image', { exact: true }).fill('ghcr.io/example/hello:1.0');
  await page.getByRole('button', { name: 'Create app' }).click();
  await expect(page).toHaveURL(/\/sites\/\d+\/app$/);
  expect(await stored(page)).toMatchObject({ app: { name: 'hello', domain: 'hello.example.com' }, env: ['TOKEN'], config: { source: 'image', image: 'ghcr.io/example/hello:1.0', port: 8080, health_path: '/health', read_only: true, database: false, limits: { memory_mb: 512 } } });
  await closeJobs(page);
  await expect(row(page, 1)).toContainText('Running now');
  await expect(row(page, 1)).toContainText('1.0');
});

test('create an app from a repository, with a database and a migration', async ({ page, start }) => {
  await start({ apps: 'ready' });
  await page.goto('/sites/new?kind=go');
  await page.getByLabel('Domains').fill('blog.example.net');
  await page.getByRole('radio', { name: 'Git repository' }).check();
  await page.getByRole('textbox', { name: 'Repository' }).fill('git@github.com:example/blog.git');
  await page.getByText('No database, no volumes').click();
  await page.getByRole('checkbox', { name: 'PostgreSQL database' }).check();
  await page.getByText('Migration, backup and restore').click();
  await page.getByLabel('Migration', { exact: true }).fill('/app migrate "all of it"');
  // Looking at another kind of site loses nothing.
  await page.getByRole('radio', { name: 'Static files' }).check();
  await page.getByRole('radio', { name: 'Go application' }).check();
  await page.getByRole('button', { name: 'Create app' }).click();
  await expect(page).toHaveURL(/\/sites\/\d+\/app$/);
  expect(await stored(page)).toMatchObject({ config: { source: 'git', database: true, commands: { migrate: ['/app', 'migrate', 'all of it'] } } });
  await closeJobs(page);
  await expect(row(page, 1)).toContainText('Running now');
  await page.getByRole('tab', { name: 'Settings' }).click();
  await expect(page.getByText('ssh-ed25519', { exact: false })).toBeVisible();
});

test('a private repository gets its deploy key before the first build', async ({ page, start }) => {
  await start({ apps: 'broken' });
  await page.goto('/sites/new?kind=go');
  await page.getByLabel('Domains').fill('shop.example.net');
  await page.getByRole('radio', { name: 'Git repository' }).check();
  await page.getByRole('textbox', { name: 'Repository' }).fill('https://github.com/example/shop.git');
  await page.getByRole('checkbox', { name: 'Private repository' }).check();
  await page.getByRole('button', { name: 'Create app' }).click();
  await expect(page.getByText('A deploy key needs the SSH address', { exact: false })).toBeVisible();
  await page.getByRole('textbox', { name: 'Repository' }).fill('git@github.com:example/shop.git');
  await page.getByRole('button', { name: 'Create app' }).click();
  await expect(page).toHaveURL(/\/sites\/\d+\/app$/);
  await expect(page.getByText('ssh-ed25519', { exact: false })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Copy key' })).toBeVisible();
  const build = page.getByRole('button', { name: 'Build and start' });
  await expect(build).toBeEnabled();
  expect(await stored(page), 'nothing was built').toMatchObject({ app: { state: 'new', release: 0 }, releases: [] });
  await expectAccessible(page);
  // The first try fails: error and key are there together.
  await build.click();
  await closeJobs(page);
  await expect(page.getByText('The last change failed: Your Git host refused the deploy key', { exact: false })).toBeVisible();
  await expect(page.getByText('ssh-ed25519', { exact: false })).toBeVisible();
  await build.click();
  await closeJobs(page);
  await expect(row(page, 2)).toContainText('Running now');
  await expect(build).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Update', exact: true })).toBeEnabled();
});

test('without Docker the form offers to switch it on', async ({ page, start }) => {
  await start({ features: 'databases' });
  await page.goto('/sites/new?kind=go');
  await expect(page.getByText('Docker is switched off.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Create app' })).toBeDisabled();
  await page.getByRole('button', { name: 'Switch on' }).click();
  await identify(page);
  await expect(page.getByRole('button', { name: 'Create app' })).toBeEnabled();
});

test('update: says before that there is a maintenance page, and becomes the running release', async ({ page, start }) => {
  await start({ apps: 'ready' });
  await page.goto('/sites/9/app');
  await page.getByRole('button', { name: 'Update', exact: true }).click();
  const question = page.getByRole('dialog', { name: 'Update orders?' });
  await expect(question).toContainText('maintenance page');
  await question.getByRole('button', { name: 'Update app' }).click();
  await closeJobs(page);
  await expect(page.getByRole('status').filter({ hasText: 'In progress: Update orders.' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Update', exact: true })).toBeDisabled();
  await expect(row(page, 8)).toContainText('In progress');
  await expect(row(page, 8)).toContainText('Running now');
  await expect(row(page, 7)).toContainText('Ready to go back to');
});

test('build from scratch: for apps from Git, also for developers', async ({ page, start }) => {
  await start({ apps: 'ready', role: 'developer' });
  await page.goto('/sites/9/app');
  await page.getByRole('button', { name: 'Update', exact: true }).click();
  const question = page.getByRole('dialog', { name: 'Update orders?' });
  await expect(question.getByRole('checkbox', { name: 'Build from scratch' })).not.toBeChecked();
  await question.getByRole('checkbox', { name: 'Build from scratch' }).check();
  await expectAccessible(page);
  await question.getByRole('button', { name: 'Update app' }).click();
  await expect(page.getByRole('heading', { name: 'Update orders from scratch' })).toBeVisible();
  await page.goto('/sites/10/app');
  await page.getByRole('button', { name: 'Update', exact: true }).click();
  await expect(page.getByRole('heading', { name: 'Update links' }), 'an image is not built').toBeVisible();
});

test('a failed update leaves the old release running and says why', async ({ page, start }) => {
  await start({ apps: 'broken' });
  await page.goto('/sites/10/app');
  await page.getByRole('button', { name: 'Update', exact: true }).click();
  await closeJobs(page);
  await expect(page.getByText('The last change failed: The health check of the new version got no answer', { exact: false })).toBeVisible();
  await expect(row(page, 4)).toContainText('Failed');
  await expect(row(page, 3)).toContainText('Running now');
});

test('go back: the database stays, unless an admin chooses its copy', async ({ page, start }) => {
  await start({ apps: 'ready' });
  await page.goto('/sites/9/app');
  await page.getByRole('button', { name: 'Go back to release 4' }).click();
  await expect(page.getByRole('dialog', { name: 'Go back to release 4?' })).toContainText('The database and files in volumes stay as they are.');
  await expect(page.getByRole('radio')).toHaveCount(0);
  await page.getByRole('button', { name: 'Cancel' }).click();
  await expect(page.getByRole('button', { name: 'Go back to release 4' })).toBeFocused();

  await page.getByRole('button', { name: 'Go back to release 5' }).click();
  await expect(page.getByRole('radio', { name: 'Keep it as it is' })).toBeChecked();
  await page.getByRole('radio', { name: 'Replace it with the copy of this release' }).check();
  await expect(page.getByText('Everything that was saved in the database since then is lost.', { exact: false })).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Go back and replace the database' }).click();
  await identify(page);
  await closeJobs(page);
  await expect(row(page, 5)).toContainText('Running now');
  await expect(row(page, 5), 'the copy was loaded').not.toContainText('With a copy of its database');
});

test('settings: secrets are kept, switching the database off asks for the name', async ({ page, start }) => {
  await start({ apps: 'ready' });
  await page.goto('/sites/9/app?tab=settings');
  await page.getByText('Start and variables').click();
  await expect(page.getByLabel('Value of MAIL_TOKEN')).toHaveValue('');
  await page.getByText('PostgreSQL, one volume').click();
  await page.getByRole('checkbox', { name: 'PostgreSQL database' }).uncheck();
  await page.getByRole('button', { name: 'Save and start' }).click();
  const question = page.getByRole('dialog', { name: 'Delete the database of orders?' });
  await question.getByRole('textbox').fill('orders');
  await question.getByRole('button', { name: 'Save and delete the database' }).click();
  await expect.poll(async () => (await stored(page)).config.database).toBe(false);
  expect((await stored(page)).env).toEqual(['MAIL_TOKEN', 'PUBLIC_URL']);
});

test('delete a release that does not run', async ({ page, start }) => {
  await start({ apps: 'ready' });
  await page.goto('/sites/9/app');
  await expect(row(page, 7)).toBeVisible();
  await expect(page.getByRole('button', { name: 'Delete release 7' })).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Delete release 6' })).toBeVisible();
  await page.getByRole('button', { name: 'Delete release 5' }).click();
  const question = page.getByRole('dialog', { name: 'Delete release 5?' });
  await expect(question).toContainText('Its image and its saved database are deleted');
  await question.getByRole('button', { name: 'Delete release' }).click();
  await expect(row(page, 5)).toHaveCount(0);
  await expect(row(page, 4)).toBeVisible();
});

test('settings: a replaced value is still in older releases', async ({ page, start }) => {
  await start({ apps: 'ready' });
  await page.goto('/sites/9/app?tab=settings');
  await page.getByText('Start and variables').click();
  const hint = page.getByText('Older releases still have the old values.', { exact: false });
  const save = async () => {
    const before = (await stored(page)).releases.length;
    await page.getByRole('button', { name: 'Save and start' }).click();
    await expect.poll(async () => (await stored(page)).releases.length).toBe(before + 1);
    await closeJobs(page);
    await expect.poll(async () => (await stored(page)).app.state).toBe('active');
  };
  await page.getByRole('button', { name: 'Add variable' }).click();
  await page.getByLabel('Name of variable 3').fill('EXTRA');
  await save();
  await expect(hint, 'a new variable leaves no old value').toHaveCount(0);
  await page.getByLabel('Value of MAIL_TOKEN').fill('n3w');
  await save();
  await expect(hint).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('link', { name: 'Show releases' }).click();
  await expect(row(page, 9)).toContainText('Running now');
});

test('settings: a removed volume says what happens to its data', async ({ page, start }) => {
  await start({ apps: 'ready' });
  await page.goto('/sites/9/app?tab=settings');
  await page.getByText('PostgreSQL, one volume').click();
  const note = page.getByRole('status').filter({ hasText: 'uploads: Its data stays on the server until the app is deleted.' });
  await expect(note).toHaveCount(0);
  await page.getByRole('button', { name: 'Remove volume 1' }).click();
  await expect(note).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Add volume' }).click();
  await page.getByLabel('Name of volume 1').fill('uploads');
  await expect(note).toHaveCount(0);
  await page.getByRole('button', { name: 'Remove volume 1' }).click();
  await page.getByRole('button', { name: 'Save and start' }).click();
  await expect(page.getByRole('dialog', { name: /Delete/ })).toHaveCount(0);
  await expect.poll(async () => (await stored(page)).config.volumes).toEqual([]);
});

test('logs of the app and of its database', async ({ page, start }) => {
  await start({ apps: 'ready' });
  await page.goto('/sites/9/app?tab=logs');
  await page.getByLabel('Search the log').fill('payment');
  await expect(page.getByRole('region', { name: 'Log of orders' })).toContainText('payment provider timed out');
  await page.getByLabel('Search the log').fill('');
  await page.getByRole('button', { name: 'Database' }).click();
  await expect(page.getByRole('region', { name: 'Log of orders, Database' })).toContainText('checkpoint complete');
});

test('delete: lists what goes, offers a backup and wants the name', async ({ page, start }) => {
  await start({ apps: 'ready' });
  await page.goto('/sites/9/app');
  await page.getByRole('button', { name: 'More actions' }).click();
  await expect(page.getByRole('menuitem', { name: 'Move to trash' })).toHaveCount(0);
  await page.getByRole('menuitem', { name: 'Delete app' }).click();
  const dialog = page.getByRole('dialog', { name: 'Delete the app orders?' });
  await expect(dialog.getByRole('listitem')).toHaveCount(5);
  await expect(dialog.getByRole('checkbox', { name: 'Make a last backup first' })).toBeChecked();
  await expect(dialog.getByRole('button', { name: 'Delete app' })).toBeDisabled();
  await expectAccessible(page);
  await dialog.getByRole('textbox').fill('orders');
  await dialog.getByRole('button', { name: 'Delete app' }).click();
  const request = page.waitForRequest((one) => one.method() === 'DELETE');
  await identify(page);
  expect(new URL((await request).url()).search).toBe('?backup=true');
  await expect(page).toHaveURL('/sites');
  await expect(page.getByRole('link', { name: 'orders.example.com' })).toHaveCount(0);
});

test('delete without a backup plan points to setting one up', async ({ page, start }) => {
  await start({ apps: 'unplanned' });
  await page.goto('/sites/9/settings?tab=danger');
  await page.getByRole('button', { name: 'Delete app' }).click();
  await page.getByRole('link', { name: 'Set up a backup first' }).click();
  await expect(page).toHaveURL('/docker/3?tab=backups');
  await expect(page.getByText('This stack has no backups.', { exact: false })).toBeVisible();
});

test('lists: apps under Docker and among the sites; their stacks lead to them', async ({ page, start }) => {
  await start({ apps: 'ready' });
  await page.goto('/sites');
  await expect(page.getByRole('row', { name: /orders\.example\.com/ })).toContainText('Container app');
  await page.goto('/docker');
  await expect(page.getByRole('table', { name: 'Apps with a domain' }).getByRole('row')).toHaveCount(3);
  await page.getByRole('table', { name: 'Stacks' }).getByRole('link', { name: 'orders', exact: true }).click();
  await expect(page.getByText('This stack runs the app orders.', { exact: false })).toBeVisible();
  for (const name of ['Restart', 'Stop', 'More actions']) await expect(page.getByRole('button', { name, exact: true })).toHaveCount(0);
  await expect(page.getByRole('navigation', { name: 'Parts of the stack' }).getByRole('link')).toHaveText(['Overview', 'Logs', 'Backups']);
  await page.getByRole('link', { name: 'Open the app' }).click();
  await expect(page).toHaveURL('/sites/9/app');
});

for (const role of ['viewer', 'customer', 'developer'] as const) {
  test(`${role}: sees the app and only what the role may do`, async ({ page, start }) => {
    await start({ apps: 'ready', role });
    const refused: string[] = [];
    page.on('response', (response) => response.status() === 403 && refused.push(response.url()));
    await page.goto('/sites/9');
    await settled(page);
    await page.getByRole('link', { name: 'Open the app' }).click();
    await settled(page);
    await expect(row(page, 7)).toContainText('Running now');
    const may = role === 'viewer' ? 0 : 1;
    for (const name of ['Update', 'Restart', 'Stop', 'Go back to release 5']) await expect(page.getByRole('button', { name, exact: true })).toHaveCount(may);
    await expect(page.getByRole('button', { name: /^Delete release/ })).toHaveCount(0);
    await expect(page.getByRole('tab', { name: 'Settings' })).toHaveCount(0);
    await expect(page.getByRole('link', { name: 'Open backups' })).toHaveCount(0);
    if (may) {
      await page.getByRole('button', { name: 'Go back to release 5' }).click();
      await expect(page.getByRole('dialog')).toContainText('The database and files in volumes stay as they are.');
      await expect(page.getByRole('dialog')).toContainText('It starts with the current variables');
      await expect(page.getByRole('radio')).toHaveCount(0);
      await page.getByRole('button', { name: 'Cancel' }).click();
    }
    await page.getByRole('tab', { name: 'Logs' }).click();
    await expect(page.getByRole('button', { name: 'Database' })).toBeVisible();
    await settled(page);
    expect(refused, 'nothing the role may not read is asked for').toEqual([]);
  });
}

const PAGES: [string, string, Start?][] = [
  ['new app', '/sites/new?kind=go'], ['new app without Docker', '/sites/new?kind=go', { features: 'none' }], ['app', '/sites/9/app'], ['settings', '/sites/9/app?tab=settings'], ['settings of an image', '/sites/10/app?tab=settings'], ['logs', '/sites/9/app?tab=logs'],
  ['site of an app', '/sites/9'], ['app for a viewer', '/sites/9/app', { role: 'viewer' }], ['no app', '/sites/1/app'], ['Docker', '/docker'], ['stack of an app', '/docker/3'],
];
for (const theme of ['light', 'dark'] as const) {
  for (const [name, path, state] of PAGES) {
    test(`${name}, ${theme}: accessible and never wider than the screen`, async ({ page, start }) => {
      await start({ apps: 'ready', ...state });
      await useTheme(page, theme);
      await page.goto(path);
      await settled(page);
      // Folded groups count as well.
      for (const summary of await page.locator('main summary').all()) await summary.click();
      await expectAccessible(page);
      await page.setViewportSize({ width: 360, height: 740 });
      await settled(page);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
      expect(await page.evaluate(() => [...document.querySelectorAll('main .card, main button, main select, main input')].filter((e) => !e.closest('.overflow-x-auto, .log') && e.getBoundingClientRect().right > 360).map((e) => e.outerHTML.slice(0, 80)))).toEqual([]);
      await expectAccessible(page);
    });
  }
}
