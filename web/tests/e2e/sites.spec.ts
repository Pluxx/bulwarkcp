import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test, useTheme, type Start } from './fixtures.ts';

const PAGES: [string, string, Start?][] = [
  ...['', '/files', '/files?path=public/images', '/files?edit=public/index.php', '/settings', '/env', '/deploy', '/cron', '/sftp', '/logs', '/copies'].map((path): [string, string] => [`site${path}`, `/sites/1${path}`]),
  ['trash', '/sites/trash'], ['failed site', '/sites/7'], ['suspended site', '/sites/5/settings'], ['staging copy', '/sites/6/copies'], ['trashed site', '/sites/8'], ['site without Git', '/sites/2/deploy'],
  ['app', '/sites/4/settings'], ['speed of a site', '/sites/1/settings?tab=speed'], ['missing site', '/sites/99'], ['site for a viewer', '/sites/1', { role: 'viewer', features: 'none' }], ['no access', '/sites/1/files', { role: 'viewer' }],
];
for (const theme of ['light', 'dark'] as const) {
  for (const [name, path, state] of PAGES) {
    test(`${name}, ${theme}: accessible and never wider than the screen`, async ({ page, start }) => {
      await start(state);
      await useTheme(page, theme);
      const refused: string[] = [];
      page.on('response', (response) => response.status() === 403 && refused.push(response.url()));
      await page.goto(path);
      await settled(page);
      await expectAccessible(page);
      await page.setViewportSize({ width: 360, height: 740 });
      await settled(page);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
      expect(await page.evaluate(() => [...document.querySelectorAll('main .card, main button, main select')].filter((e) => !e.closest('.overflow-x-auto, .log') && e.getBoundingClientRect().right > 360).map((e) => e.outerHTML.slice(0, 80)))).toEqual([]);
      await expectAccessible(page);
      expect(refused).toEqual([]);
    });
  }
}

const dialog = (page: Page) => page.getByRole('dialog').last();
/** Confirms the identity, when the server asks for it. */
async function identify(page: Page) {
  await dialog(page).getByLabel('Code from your authenticator app').fill('123456');
  await dialog(page).getByRole('button', { name: 'Confirm' }).click();
}
const open = async (page: Page, path: string) => {
  await page.goto(path);
  await settled(page);
};

test('files: folders, new folder, rename, access and delete by keyboard and menu', async ({ page, start }) => {
  await start();
  await open(page, '/sites/1/files');
  await page.getByRole('link', { name: 'public', exact: true }).focus();
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/path=public$/);
  await expect(page.getByRole('link', { name: 'images', exact: true })).toBeFocused();
  await page.keyboard.press('ArrowDown');
  await expect(page.locator('[data-entry="uploads"]')).toBeFocused();
  await page.keyboard.press('Backspace');
  await expect(page.getByRole('link', { name: 'public', exact: true })).toBeFocused();

  await page.getByRole('button', { name: 'New', exact: true }).click();
  await page.getByRole('menuitem', { name: 'New folder' }).click();
  await dialog(page).getByLabel('Name').fill('public');
  await page.keyboard.press('Enter');
  await expect(dialog(page).getByText('exists here already')).toBeVisible();
  await expectAccessible(page);
  await dialog(page).getByLabel('Name').fill('assets');
  await page.keyboard.press('Enter');
  await expect(page.locator('[data-entry="assets"]')).toBeFocused();

  await page.keyboard.press('F2');
  await dialog(page).getByLabel('Folder').fill('nowhere');
  await page.keyboard.press('Enter');
  await expect(dialog(page).getByText('This folder does not exist.')).toBeVisible();
  await dialog(page).getByLabel('Folder').fill('public');
  await page.keyboard.press('Enter');
  await expect(page.locator('[data-entry="assets"]')).toHaveCount(0);

  await page.getByRole('button', { name: 'Actions for composer.json' }).click();
  await page.getByRole('menuitem', { name: 'Change access' }).click();
  await expectAccessible(page);
  await dialog(page).getByRole('radio', { name: 'Custom' }).check();
  await dialog(page).getByRole('checkbox', { name: 'Everyone else, such as the web server: Change' }).check();
  await expect(dialog(page).getByText('Everyone else may change it')).toBeVisible();
  await expectAccessible(page);
  await dialog(page).getByRole('radio', { name: 'Private' }).check();
  await dialog(page).getByRole('button', { name: 'Change access' }).click();
  await expect(page.getByRole('row', { name: /composer\.json/ })).toContainText('Private');

  await page.locator('[data-entry="composer.json"]').focus();
  await page.keyboard.press('Delete');
  await dialog(page).getByRole('button', { name: 'Delete' }).click();
  await expect(page.locator('[data-entry="composer.json"]')).toHaveCount(0);
});

test('files: uploads ask before they replace something and show progress', async ({ page, start }) => {
  await start();
  await open(page, '/sites/1/files');
  const picker = page.locator('input[type=file][multiple]');
  await picker.setInputFiles([{ name: 'README.md', mimeType: 'text/plain', buffer: Buffer.from('new') }, { name: 'big.bin', mimeType: 'application/octet-stream', buffer: Buffer.alloc(9 * 1024 ** 2, 'a') }]);
  await expect(dialog(page)).toContainText('README.md');
  await dialog(page).getByRole('button', { name: 'Replace' }).click();
  await expect(page.getByRole('region', { name: 'Uploads' }).getByText('Uploaded')).toHaveCount(2);
  await expect(page.getByRole('row', { name: /big\.bin/ })).toContainText('9');
  await expectAccessible(page);
});

test('files: 1200 entries draw only what is visible', async ({ page, start }) => {
  await start();
  await open(page, '/sites/1/files?path=public/images');
  await expect(page.locator('[data-entry="photo-0001.jpg"]')).toBeVisible();
  expect(await page.locator('[data-entry]').count()).toBeLessThan(100);
});

test('files: text search opens a file', async ({ page, start }) => {
  await start();
  await open(page, '/sites/1/files');
  await page.getByRole('button', { name: 'Find text' }).click();
  await dialog(page).getByLabel('Text').fill('namespace');
  await page.keyboard.press('Enter');
  await expect(dialog(page).getByText('one line found')).toBeVisible();
  await expectAccessible(page);
  await dialog(page).getByRole('link', { name: /src\/Kernel\.php/ }).click();
  await expect(page.locator('.cm-content')).toContainText('final class Kernel');
});

test('editor: a file changed meanwhile is never overwritten without asking', async ({ page, start, context }) => {
  await start();
  await open(page, '/sites/1/files?edit=README.md');
  const editor = page.locator('.cm-content');
  await editor.click();
  await page.keyboard.press('Control+End');
  await page.keyboard.type('Mine');
  await expect(page.getByText('Not saved')).toBeVisible();

  const { csrf } = await (await context.request.get('/api/session')).json();
  await context.request.put('/api/sites/1/files/content', { headers: { 'X-CSRF-Token': csrf }, data: { path: 'README.md', text: '# Shop\n\nTheirs\n' } });
  await page.keyboard.press('Control+s');
  await expect(page.getByText('changed on the server while you were editing')).toBeVisible();
  await page.getByRole('button', { name: 'Show the difference' }).click();
  await expect(page.getByRole('region', { name: 'From the server’s version to yours' })).toContainText('Theirs');
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Save my version' }).click();
  await expect(page.getByText('Saved', { exact: true })).toBeVisible();

  await editor.click();
  await page.keyboard.type('More');
  await page.getByRole('link', { name: 'Back to the folder' }).click();
  await dialog(page).getByRole('button', { name: 'Cancel' }).click();
  await expect(page).toHaveURL(/edit=/);
  await page.getByRole('link', { name: 'Back to the folder' }).click();
  await dialog(page).getByRole('button', { name: 'Discard changes' }).click();
  await expect(page.locator('[data-entry="README.md"]')).toBeVisible();
});

test('settings: problems show at the field, the preview shows the difference, then it saves', async ({ page, start }) => {
  await start();
  await open(page, '/sites/1/settings');
  await expect(page.getByRole('button', { name: 'Save changes' })).toHaveCount(0);
  const domains = page.getByLabel('Domains of this site');
  await domains.fill('shop.example.com\nnot a domain');
  await page.getByRole('button', { name: 'Preview changes' }).click();
  await expect(domains).toBeFocused();
  await expect(page.getByText('is not a domain such as')).toBeVisible();
  await expectAccessible(page);
  await domains.fill('shop.example.com\nnew.example.com');
  await expect(page.getByText('certificate does not cover new.example.com')).toBeVisible();
  await page.getByRole('button', { name: 'Preview changes' }).click();
  await expect(dialog(page)).toContainText('server_name shop.example.com new.example.com;');
  await expectAccessible(page);
  await dialog(page).getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByText('You have unsaved changes')).toHaveCount(0);
  await expect(domains).toHaveValue('shop.example.com\nnew.example.com');

  await page.getByRole('tab', { name: 'Access' }).click();
  await page.getByLabel('Maintenance mode').check();
  await page.getByRole('link', { name: 'Overview', exact: true }).first().click();
  await expect(dialog(page)).toContainText('Leave without saving?');
});

test('settings: FrankenPHP can be chosen once it is installed', async ({ page, start }) => {
  await start();
  await open(page, '/sites/1/settings?tab=runtime');
  await expect(page.getByRole('radio', { name: /^FrankenPHP/ })).toHaveCount(0);
  await page.getByRole('link', { name: 'Open System, Components' }).click();
  await page.getByRole('listitem').filter({ hasText: 'FrankenPHP' }).getByRole('button').click();
  await expect(page.getByRole('listitem').filter({ hasText: 'FrankenPHP' })).toContainText('Installed');

  await open(page, '/sites/1/settings?tab=runtime');
  await page.getByRole('radio', { name: /^FrankenPHP/ }).check();
  await expect(page.getByLabel('PHP version')).toHaveCount(0);
  await page.getByLabel('Keep the app loaded').check();
  await page.getByLabel('Worker script').fill('../index.php');
  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByText('Enter a PHP file inside the public folder')).toBeVisible();
  await expectAccessible(page);
  await page.getByLabel('Worker script').fill('index.php');
  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByText('You have unsaved changes')).toHaveCount(0);
  await expect(page.getByRole('radio', { name: /^FrankenPHP/ })).toBeChecked();

  await page.getByRole('radio', { name: /^PHP-FPM/ }).check();
  await expect(page.getByLabel('Worker script')).toHaveCount(0);
  await expect(page.getByLabel('PHP version')).toBeVisible();
});

test('settings: parts keep what was typed, and an error opens its part', async ({ page, start }) => {
  await start();
  await open(page, '/sites/1/settings');
  await page.getByLabel('Domains of this site').fill('not a domain');
  await page.getByRole('tab', { name: 'Domains' }).focus();
  await page.keyboard.press('ArrowRight');
  await expect(page.getByRole('tab', { name: 'Runtime' })).toBeFocused();
  await expect(page).toHaveURL(/tab=runtime$/);
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByLabel('Domains of this site')).toBeFocused();
  await expect(page.getByLabel('Domains of this site')).toHaveValue('not a domain');
});

test('settings: a developer sees the limits but cannot change them', async ({ page, start }) => {
  await start({ role: 'developer' });
  await open(page, '/sites/1/settings?tab=runtime');
  for (const name of ['Limits', 'Caches']) await page.locator('summary').filter({ hasText: name }).click();
  await expect(page.getByText('Only an admin can change').first()).toBeVisible();
  const memory = page.getByLabel('Memory (MB)', { exact: true }); // of the site and of its cache
  await expect(memory).toHaveCount(2);
  for (const field of await memory.all()) await expect(field).not.toBeEditable();
  await expectAccessible(page);
});

test('settings: logins are saved on their own', async ({ page, start }) => {
  await start();
  await open(page, '/sites/1/settings?tab=access');
  await page.getByRole('button', { name: 'Add login' }).click();
  await dialog(page).getByLabel('User name').fill('kim');
  await dialog(page).getByLabel('Password', { exact: true }).fill('short');
  await page.keyboard.press('Enter');
  await expect(dialog(page).getByText('Use 8 to 72 characters.')).toBeVisible();
  await expectAccessible(page);
  await dialog(page).getByLabel('Password', { exact: true }).fill('long enough');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('button', { name: 'Remove the login kim' })).toBeVisible();
  await expect(page.getByText('You have unsaved changes')).toHaveCount(0);
});

test('variables, keys and cron can be added', async ({ page, start }) => {
  await start();
  await open(page, '/sites/1/env');
  await page.getByRole('button', { name: 'Add variable' }).click();
  await dialog(page).getByLabel('Name').fill('API_KEY');
  await dialog(page).getByLabel('Value').fill('very-secret');
  await expectAccessible(page);
  await dialog(page).getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('row', { name: /API_KEY/ })).toBeVisible();
  await expect(page.getByText('very-secret')).toHaveCount(0);

  await open(page, '/sites/1/sftp');
  await page.getByRole('button', { name: 'Add key' }).click();
  await dialog(page).getByLabel('Name').fill('Laptop');
  await dialog(page).getByLabel('Public key').fill('-----BEGIN OPENSSH PRIVATE KEY-----');
  await dialog(page).getByRole('button', { name: 'Add key' }).click();
  await expect(dialog(page).getByText('This is a private key')).toBeVisible();
  await expectAccessible(page);
  await dialog(page).getByLabel('Public key').fill('ssh-ed25519 AAAAC3Nza me');
  await dialog(page).getByRole('button', { name: 'Add key' }).click();
  await expect(page.getByRole('row', { name: /Laptop/ })).toBeVisible();

  await open(page, '/sites/2/cron');
  await page.getByRole('button', { name: 'Add command' }).click();
  await dialog(page).getByLabel('Name').fill('Mails');
  await dialog(page).getByLabel('Command').fill('php artisan "send mails"');
  await dialog(page).getByLabel('How often?').selectOption('Every week');
  await expect(dialog(page).getByText('Runs: Every Monday at 03:00')).toBeVisible();
  await expectAccessible(page);
  await dialog(page).getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('row', { name: /Mails/ })).toContainText('Every Monday at 03:00');
});

test('Git deploy: set up, secret shown once, deploy, go back', async ({ page, start }) => {
  await start();
  await open(page, '/sites/2/deploy');
  await page.getByRole('button', { name: 'Set up Git deploy' }).click();
  await dialog(page).getByLabel('Repository').fill('git@github.com:example/blog.git');
  await dialog(page).getByRole('checkbox', { name: /npm ci/ }).check();
  await dialog(page).getByRole('checkbox', { name: /composer install/ }).check();
  await dialog(page).getByLabel('Kept between deploys').fill('public\npublic/uploads');
  await dialog(page).getByRole('button', { name: 'Save' }).click();
  await expect(dialog(page).getByText('lies inside another entry')).toBeVisible();
  await expectAccessible(page);
  await dialog(page).getByLabel('Kept between deploys').fill('public/uploads');
  await dialog(page).getByRole('button', { name: 'Save' }).click();
  await expect(page.getByText('the site is served from current/public')).toBeVisible();
  await expect(page.getByText('ssh-ed25519')).toBeVisible();
  await page.getByRole('button', { name: 'Create a secret' }).click();
  await expect(page.getByText('whsec_')).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Deploy now' }).click();
  await expect(page.getByText('online now')).toBeVisible();

  await open(page, '/sites/1/deploy');
  await page.getByRole('button', { name: /^Go back to this version/ }).click();
  await expect(dialog(page)).toContainText('The database is not changed');
});

test('staging: creating copies databases, pushing needs the live domain', async ({ page, start }) => {
  await start();
  await open(page, '/sites/1/copies');
  await page.getByRole('button', { name: 'Create staging copy' }).click();
  await expect(dialog(page).getByLabel('Domain of the copy')).toHaveValue('staging.shop.example.com');
  await expect(dialog(page).getByRole('checkbox', { name: 'Copy the databases too' })).toBeDisabled();
  await expectAccessible(page);

  await open(page, '/sites/6/copies');
  await page.getByRole('button', { name: 'Bring to live site' }).click();
  await expect(dialog(page)).toContainText('.before-clone-');
  await expect(dialog(page)).toContainText('Databases are not pushed');
  await dialog(page).getByRole('button', { name: 'Replace the live files' }).click();
  await expect(dialog(page).getByText('This does not match.')).toBeVisible();
  await expectAccessible(page);
  await dialog(page).getByRole('textbox').fill('shop.example.com');
  await dialog(page).getByRole('button', { name: 'Replace the live files' }).click();
  await identify(page);
  await expect(page.getByText(/Push staging\.shop/).first()).toBeVisible();
});

test('logs: explain the selection or the last errors, follow only on request', async ({ page, start }) => {
  await start();
  await page.clock.install();
  // Playwright can't read the body of a request that fetch got as an object.
  const texts: string[] = [];
  await page.exposeFunction('sentText', (body: string) => texts.push(JSON.parse(body).text));
  await page.addInitScript(() => {
    const { fetch } = window;
    window.fetch = async (input, init) => {
      if (input instanceof Request && input.url.endsWith('/ai/explain')) await (window as unknown as { sentText: (body: string) => Promise<void> }).sentText(await input.clone().text());
      return fetch(input, init);
    };
  });
  let asked = 0;
  page.on('request', (request) => request.url().includes('/logs?') && asked++);
  await open(page, '/sites/1/logs');
  const sent = async () => {
    await page.getByRole('button', { name: /^Explain Log/ }).click();
    const notice = dialog(page).getByRole('button', { name: 'I understand, continue' });
    await expect(notice.or(dialog(page).getByText('PHP-FPM is not running'))).toBeVisible();
    if (await notice.isVisible()) await notice.click();
    await expect(dialog(page).getByText('PHP-FPM is not running')).toBeVisible();
    await expectAccessible(page);
    await page.keyboard.press('Escape');
    return texts.at(-1)!.split('\n');
  };
  const errors = await sent();
  expect(errors).toHaveLength(40);
  expect(errors.every((line) => line.includes(' 404 '))).toBe(true);
  await page.locator('.log-line').last().click({ clickCount: 3 });
  expect(await sent()).toHaveLength(1);

  const before = asked;
  await page.clock.runFor(20_000);
  expect(asked).toBe(before);
  await page.getByRole('switch', { name: 'Follow' }).click();
  await expect(page.getByText('New lines appear every 5 seconds')).toBeVisible();
  await expect.poll(() => asked).toBe(before + 1);
  await page.clock.runFor(5500);
  await expect.poll(() => asked).toBe(before + 2);
  await page.getByRole('switch', { name: 'Follow' }).click();
  await page.clock.runFor(20_000);
  expect(asked).toBe(before + 2);
});

test('logs keep their address and suspend and trash work', async ({ page, start }) => {
  await start();
  await open(page, '/sites/1/logs');
  await page.getByRole('button', { name: 'Cron', exact: true }).click();
  await expect(page).toHaveURL(/log=cron/);
  await expect(page.getByText('no connection to the mail server')).toBeVisible();

  await page.getByRole('button', { name: 'More actions' }).click();
  await page.getByRole('menuitem', { name: 'Suspend' }).click();
  await dialog(page).getByRole('button', { name: 'Suspend site' }).click();
  await expect(page.getByRole('button', { name: 'Bring online' })).toBeVisible();

  await open(page, '/sites/8');
  await expect(page.getByText('This site is in the trash')).toBeVisible();
  await open(page, '/sites/trash');
  await page.getByRole('button', { name: 'Delete for good: old.example.com' }).click();
  await expect(dialog(page)).toContainText('databases');
  await dialog(page).getByRole('textbox').fill('old');
  await expectAccessible(page);
  await dialog(page).getByRole('button', { name: 'Delete for good' }).click();
  await identify(page);
  await expect(page.getByText('The trash is empty')).toBeVisible();
});

test('a developer sees no admin actions, a viewer only looks', async ({ page, start }) => {
  const tabs = page.getByRole('navigation', { name: 'Parts of the site' });
  await start({ role: 'developer' });
  await open(page, '/sites/1/settings');
  await expect(tabs.getByRole('link', { name: 'Copies' })).toHaveCount(0);
  await expect(page.getByText('Danger zone')).toHaveCount(0);
  await start({ role: 'viewer' });
  await open(page, '/sites/1/cron');
  await expect(tabs.getByRole('link')).toHaveText(['Overview', 'Packages', 'Cron', 'Logs', 'Traffic']);
  await expect(page.getByRole('switch')).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Add command' })).toHaveCount(0);
});

test('files: a file the listing did not show is only replaced after asking', async ({ page, context, start }) => {
  await start();
  await open(page, '/sites/1/files');
  await expect(page.locator('[data-entry="README.md"]')).toBeVisible();
  const { csrf } = await (await context.request.get('/api/session')).json();
  await context.request.put('/api/sites/1/files/raw?path=late.txt&offset=0&final=true', { headers: { 'x-csrf-token': csrf, 'content-type': 'application/octet-stream' }, data: 'theirs' });
  await page.locator('input[type=file][multiple]').setInputFiles({ name: 'late.txt', mimeType: 'text/plain', buffer: Buffer.from('mine') });
  await expect(dialog(page)).toContainText('late.txt');
  await expectAccessible(page);
  await dialog(page).getByRole('button', { name: 'Cancel' }).click();
  const uploads = page.getByRole('region', { name: 'Uploads' });
  await expect(uploads).toContainText('the file on the server was kept');
  await uploads.getByRole('button', { name: 'Try again' }).click();
  await dialog(page).getByRole('button', { name: 'Replace' }).click();
  await expect(uploads.getByText('Uploaded')).toBeVisible();
});

test('several variables are saved at once and Git deploy can be removed', async ({ page, start }) => {
  await start();
  await open(page, '/sites/1/env');
  await page.getByRole('button', { name: 'Add several' }).click();
  await dialog(page).getByLabel('Variables').fill('ONE=1\nnot a line');
  await dialog(page).getByRole('button', { name: 'Save all' }).click();
  await expect(dialog(page).getByText('Line 2 is not NAME=value')).toBeVisible();
  await expectAccessible(page);
  await dialog(page).getByLabel('Variables').fill('ONE=1\nTWO=2');
  await dialog(page).getByRole('button', { name: 'Save all' }).click();
  await expect(page.getByRole('row', { name: /TWO/ })).toBeVisible();

  await open(page, '/sites/1/deploy');
  await page.getByRole('button', { name: 'More for Git deploy' }).click();
  await page.getByRole('menuitem', { name: 'Remove Git deploy' }).click();
  await expect(dialog(page)).toContainText('the site keeps running');
  await expectAccessible(page);
  await dialog(page).getByRole('button', { name: 'Remove Git deploy' }).click();
  await expect(page.getByRole('button', { name: 'Set up Git deploy' })).toBeVisible();
});

test('a viewer sees when the last backup worked, not where it goes', async ({ page, start }) => {
  await start({ role: 'viewer' });
  await open(page, '/sites/1');
  await expect(page.getByText('The last backup worked')).toBeVisible();
  await expect(page.getByRole('link', { name: 'Backups', exact: true })).toHaveCount(0);
});
