import { expect, expectAccessible, settled, test, useTheme, type Start } from './fixtures.ts';

const PAGES: [string, Start?][] = [
  ['/backups/panel'], ['/backups/panel', { care: 'unsaved,rebuild' }], ['/backups/panel', { empty: '1', care: 'unsaved' }], ['/security/ssh'], ['/security/ssh', { care: 'nokeys,foreign' }], ['/security/ssh', { care: 'stuck' }], ['/system/time'], ['/system/time', { care: 'noswap,noclock' }],
  ['/system/log'], ['/system/mail'], ['/system/mail', { care: 'nomail' }], ['/system/storage-limits'], ['/system/storage-limits', { care: 'noquota' }], ['/monitoring/disks'], ['/monitoring/disks', { care: 'nodisks' }],
];
for (const theme of ['light', 'dark'] as const) {
  for (const [path, state = {}] of PAGES) {
    test(`${path} ${Object.values(state).join()}, ${theme}: accessible and never wider than the screen`, async ({ page, start }) => {
      await start(state);
      await useTheme(page, theme);
      await page.goto(path);
      await settled(page);
      await expectAccessible(page);
      await page.setViewportSize({ width: 360, height: 740 });
      await settled(page);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
      expect(await page.evaluate(() => [...document.querySelectorAll('main .card, main button, main select')].filter((e) => !e.closest('.overflow-x-auto, .log, .overflow-auto') && e.getBoundingClientRect().right > 360).map((e) => e.outerHTML.slice(0, 80)))).toEqual([]);
      await expectAccessible(page);
    });
  }
}

test('SSH: a change says whom it shuts out, survives a reload and is kept', async ({ page, start }) => {
  await start();
  await page.goto('/security/ssh');
  await page.getByRole('checkbox', { name: 'Sign-in with a password' }).uncheck();
  await page.getByLabel('Port').fill('2222');
  await page.getByRole('button', { name: 'Check the change…' }).click();
  await expect(page.getByText('Choose a port below 1024.', { exact: false })).toBeVisible();
  await page.getByLabel('Port').fill('222');
  await page.getByRole('button', { name: 'Check the change…' }).click();
  const question = page.getByRole('dialog', { name: 'Change the SSH sign-in?' });
  await expect(question).toContainText('SSH answers on port 222 instead of 22.');
  await expect(question).toContainText('Can no longer sign in: deploy');
  await expectAccessible(page);
  await question.getByRole('button', { name: 'Try the change' }).click();
  await page.getByLabel('Code from').or(page.getByLabel(/code/i)).first().fill('123456');
  await page.keyboard.press('Enter');
  const trial = page.getByRole('dialog', { name: 'Can you still sign in?' });
  await expect(trial).toContainText('ssh -p 222 robin@');
  await expectAccessible(page);
  await page.reload();
  await expect(trial).toContainText('ssh -p 222 robin@');
  await trial.getByRole('button', { name: 'Keep the new settings' }).click();
  await expect(page.getByText('The new SSH settings stay')).toBeVisible();
  await expect(page.getByRole('region', { name: 'In force' })).toContainText('222');
});

test('SSH: a change that could not be taken back yet is said, and no other can be made', async ({ page, start }) => {
  await start({ care: 'stuck' });
  await page.goto('/security/ssh');
  await expect(page.getByRole('heading', { name: 'The previous settings are not back yet' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Check the change…' })).toHaveCount(0);
});

test('SSH: passwords stay on while no account has a key', async ({ page, start }) => {
  await start({ care: 'nokeys' });
  await page.goto('/security/ssh');
  await expect(page.getByText('ssh-copy-id robin@')).toBeVisible();
  await page.getByRole('checkbox', { name: 'Sign-in with a password' }).uncheck();
  await page.getByRole('button', { name: 'Check the change…' }).click();
  const question = page.getByRole('dialog');
  await expect(question.getByRole('alert')).toContainText('Add a key first.');
  await expect(question.getByRole('button', { name: 'Try the change' })).toBeDisabled();
});

test('after a return the overview leads to the list, which sets up the rest', async ({ page, start }) => {
  await start({ care: 'rebuild', confirm: 'off' });
  await page.goto('/');
  await expect(page.getByText('3 entries are not set up on this server yet.')).toBeVisible();
  await page.getByRole('link', { name: 'Show the list' }).click();
  await page.getByRole('button', { name: 'Set up the rest' }).click();
  await expect(page.getByText('4 of 4 are set up')).toBeVisible();
  await page.getByRole('button', { name: 'Close this list' }).click();
  await expect(page.getByText('4 of 4 are set up')).toHaveCount(0);
});

test('a panel without a backup is mentioned where backups are', async ({ page, start }) => {
  await start({ care: 'unsaved', confirm: 'off' });
  await page.goto('/backups');
  await page.getByRole('link', { name: 'Set up the backup' }).click();
  await page.getByRole('button', { name: 'Save schedule' }).click();
  const once = page.getByRole('dialog', { name: 'Store this password now' });
  await expect(once).toContainText('mock-panel-password-Zk3v');
  await expectAccessible(page);
  await expect(once.getByRole('button', { name: 'Done' })).toBeDisabled();
  await once.getByRole('checkbox', { name: /^Password stored/ }).check();
  await once.getByRole('button', { name: 'Done' }).click();
  await page.getByRole('button', { name: 'Back up now' }).click();
  await page.keyboard.press('Escape');
  await expect(page.getByRole('region', { name: 'Backups', exact: true }).getByRole('row')).toHaveCount(2);
});

test('the password of the panel backup can be changed, and is not shown again', async ({ page, start }) => {
  await start({ confirm: 'off' });
  await page.goto('/backups/panel');
  await page.getByLabel('Password of this backup').selectOption('Choose a new one');
  await page.getByLabel('Your password').fill('short');
  await page.getByRole('button', { name: 'Save schedule' }).click();
  await expect(page.getByText('Use at least 12 characters', { exact: false })).toBeVisible();
  await page.getByLabel('Your password').fill('a long password of my own');
  await page.getByRole('button', { name: 'Save schedule' }).click();
  await expect(page.getByLabel('Password of this backup')).toHaveValue('panel');
  await expect(page.getByRole('dialog')).toHaveCount(0);
});

test('processes: only those of sites can be ended', async ({ page, start }) => {
  await start({ confirm: 'off' });
  await page.goto('/system/processes');
  await page.getByRole('searchbox', { name: 'Filter processes' }).fill('php-fpm');
  await page.getByRole('button', { name: /^Actions for process/ }).first().click();
  await page.getByRole('menuitem', { name: 'End at once…' }).click();
  const question = page.getByRole('dialog', { name: /End process \d+\?/ });
  await expect(question).toContainText('php-fpm: pool shop, of s_shop.');
  await question.getByRole('button', { name: 'End at once' }).click();
  await expect(question).toHaveCount(0);
  await page.getByRole('searchbox', { name: 'Filter processes' }).fill('mariadbd');
  await expect(page.getByRole('button', { name: /^Actions for process/ })).toHaveCount(0);
});

test('packages are held and let go', async ({ page, start }) => {
  await start({ confirm: 'off' });
  await page.goto('/system/updates');
  await expect(page.getByText('2 for security, 3 in total')).toBeVisible();
  await page.getByRole('button', { name: 'Hold curl at its version' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Hold this version' }).click();
  const held = page.getByRole('region', { name: 'Held packages' });
  await expect(held).toContainText('curl');
  await expect(page.getByText('1 for security, 2 in total')).toBeVisible();
  await held.getByRole('button', { name: 'Allow updates of mariadb-server' }).click();
  await expect(held).not.toContainText('mariadb-server');
});

test('the system log is searched on the server and read again only on request', async ({ page, start }) => {
  await start();
  const reads: string[] = [];
  page.on('request', (request) => request.url().includes('/api/system/logs') && reads.push(request.url()));
  await page.goto('/system');
  await page.getByRole('button', { name: 'Actions for nginx' }).click();
  await page.getByRole('menuitem', { name: 'Show log' }).click();
  await expect(page.getByLabel('Source')).toHaveValue('nginx');
  await page.getByLabel('Source').selectOption('all');
  await page.getByLabel('Priority').selectOption('Errors only');
  await page.getByLabel('Search for').fill('aborted');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/priority=err&q=aborted/);
  await expect(page.getByRole('region', { name: 'System log' })).toContainText('Aborted connection');
  await expect(page.getByRole('region', { name: 'System log' })).not.toContainText('sshd');
  expect(reads).toHaveLength(4);
});

test('time zone, swap and mail are saved', async ({ page, start }) => {
  await start({ confirm: 'off', care: 'nomail' });
  await page.goto('/system/time');
  await page.getByLabel('Time zone').fill('Nowhere');
  await page.getByRole('button', { name: 'Save time zone' }).click();
  await expect(page.getByText('Choose a time zone from the list.')).toBeVisible();
  await page.getByLabel('Time zone').fill('Asia/Tokyo');
  await page.getByRole('button', { name: 'Save time zone' }).click();
  await expect(page.getByText('Time zone saved')).toBeVisible();
  await expect(page.getByLabel('Size in MB')).toHaveValue('2048');
  await page.getByRole('button', { name: 'Create swap file' }).click();
  await expect(page.getByRole('button', { name: 'Remove swap file' })).toBeVisible();

  await page.goto('/system/mail');
  await page.getByLabel('Encryption').selectOption('tls');
  await expect(page.getByLabel('Port')).toHaveValue('465');
  await page.getByLabel('Mail server').fill('smtp.example.net');
  await page.getByLabel('Password', { exact: true }).fill('secret');
  await page.getByLabel('Sender').fill('web@example.net');
  await page.getByRole('button', { name: 'Save provider' }).click();
  await expect(page.getByLabel('Password', { exact: true })).toHaveValue('');
  await expect(page.getByLabel('Mail server')).toHaveValue('smtp.example.net');
  await expect(page.getByRole('heading', { name: 'Sites that may send' })).toBeVisible();
  await page.getByRole('button', { name: 'Send test message' }).click();
  await expect(page.getByText('The provider has taken the test message.', { exact: false })).toBeVisible();
});

test('the search finds the new pages, and those of features only while they are on', async ({ page, start }) => {
  await start({ features: 'mail' });
  await page.goto('/');
  await settled(page);
  await page.keyboard.press('Control+k');
  const box = page.getByRole('combobox');
  for (const [words, name] of [['smtp', 'Mail for sites'], ['swap', 'Time and swap'], ['journal', 'System log'], ['root password', 'SSH sign-in'], ['hold', 'Held packages'], ['move server', 'Backup of this panel']] as const) {
    await box.fill(words);
    await expect(page.getByRole('option', { name })).toBeVisible();
  }
  await box.fill('smart');
  await expect(page.getByRole('option', { name: 'Disk health' })).toHaveCount(0);
});

test('an IP address as the address of the panel is explained', async ({ page, start }) => {
  await start();
  await page.goto('/settings/access');
  await page.getByLabel('Host name or IP address').fill('203.0.113.10');
  await expect(page.getByText('valid for only about 6 days', { exact: false })).toBeVisible();
  await page.getByRole('button', { name: 'Save access' }).click();
  await expect(page.getByRole('dialog')).toContainText('needs an authenticator app first');
});

test('an admin sees SSH and mail but changes neither', async ({ page, start }) => {
  await start({ role: 'admin' });
  await page.goto('/security/ssh');
  await expect(page.getByText('Only an owner can change this.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Check the change…' })).toHaveCount(0);
  await page.goto('/system/mail');
  await expect(page.getByLabel('Mail server')).toBeDisabled();
  await page.goto('/backups/panel');
  await expect(page.getByRole('tab', { name: 'This panel' }).or(page.getByRole('link', { name: 'This panel' }))).toHaveCount(0);
});
