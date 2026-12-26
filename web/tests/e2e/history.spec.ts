import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test, useTheme } from './fixtures.ts';

const dialog = (page: Page, name?: string | RegExp) => page.getByRole('dialog', name ? { name } : undefined);
async function identify(page: Page) {
  await dialog(page, 'Confirm it’s you').getByLabel('Code from your authenticator app').fill('123456');
  await page.keyboard.press('Enter');
}
const SLOW = { timeout: 15_000 };

test('uptime checks: only the fields of a kind, and what each asks for in the list', async ({ page, start }) => {
  await start();
  await page.goto('/monitoring/uptime');
  await expect(page.getByRole('row', { name: /orders\.csv/ })).toContainText('File, at most 1 day old, at least 1 KiB');
  await expect(page.getByRole('row', { name: /mail\.example\.com/ })).toContainText('Certificate, warns 21 days before it ends');
  await page.getByRole('button', { name: 'Add check' }).click();
  await dialog(page).getByLabel('What is checked?').selectOption('File');
  await expect(dialog(page).getByLabel('Text to look for')).toHaveCount(0);
  await dialog(page).getByLabel('Path of the file').fill('/etc/passwd');
  await dialog(page).getByRole('button', { name: 'Save check' }).click();
  await expect(dialog(page).getByText('without a leading slash')).toBeVisible();
  await expect(dialog(page).getByText('Choose the site this check belongs to.')).toBeVisible();
  await expectAccessible(page);
  await dialog(page).getByLabel('Path of the file').fill('var/backup.sql.gz');
  await dialog(page).getByLabel('Alert when it is older than', { exact: true }).fill('2');
  await dialog(page).getByLabel('Unit: Alert when it is older than').selectOption('Days');
  await dialog(page).getByLabel('Alert after').selectOption('the first failure');
  await dialog(page).getByLabel('Site', { exact: true }).selectOption('shop.example.com');
  await dialog(page).getByRole('button', { name: 'Save check' }).click();
  await expect(page.getByRole('row', { name: /backup\.sql\.gz/ })).toContainText('at most 2 days old');
  const checks = await (await page.context().request.get('/api/uptime')).json();
  expect(checks.at(-1)).toMatchObject({ kind: 'file', url: 'var/backup.sql.gz', alert_after: 1, options: { max_age_minutes: 2880 }, site_id: 1 });
});

test('a file from a URL appears by itself, also for a customer', async ({ page, start }) => {
  await start({ role: 'customer' });
  await page.goto('/sites/1/files');
  await page.getByRole('button', { name: 'From a URL' }).click();
  await dialog(page).getByLabel('Address').fill('https://downloads.example.org/README.md');
  await dialog(page).getByRole('button', { name: 'Load file' }).click();
  await expect(dialog(page).getByText('Something with this name exists here already.')).toBeVisible();
  await expectAccessible(page);
  await dialog(page).getByLabel('File name').fill('plugin.zip');
  await page.keyboard.press('Enter');
  await expect(dialog(page)).toHaveCount(0);
  await expect(page.getByRole('row', { name: /plugin\.zip/ })).toBeVisible(SLOW);
});

test.describe('in another time zone', () => {
  test.use({ timezoneId: 'America/New_York' });
  for (const role of ['developer', 'customer'] as const) {
    test(`a ${role} sees the time of the server, too`, async ({ page, start }) => {
      await start({ role });
      await page.goto('/sites/1/cron');
      await page.getByRole('button', { name: 'Add command' }).click();
      await dialog(page).getByLabel('How often?').selectOption('Once');
      await dialog(page).getByLabel('Date and time').fill('2031-01-15T10:00');
      await expect(dialog(page).getByText('On the server (Europe/Berlin) it is then Jan 15, 2031, 4:00 PM.')).toBeVisible();
    });
  }
  test('a command that runs once, and one that is done', async ({ page, start }) => {
    await start();
    await page.goto('/sites/1/cron');
    const done = page.getByRole('row', { name: /Move the pictures/ });
    await expect(done).toContainText(/Done\s*Does not run again/);
    await expect(done.getByRole('switch')).toHaveCount(0);
    await page.getByRole('button', { name: 'Add command' }).click();
    await dialog(page).getByLabel('Name').fill('Switch prices');
    await dialog(page).getByLabel('Command').fill('php prices.php');
    await dialog(page).getByLabel('How often?').selectOption('Once');
    await dialog(page).getByLabel('Date and time').fill('2020-01-01T10:00');
    await dialog(page).getByRole('button', { name: 'Save' }).click();
    await expect(dialog(page).getByText('This time is over.')).toBeVisible();
    await dialog(page).getByLabel('Date and time').fill('2031-01-15T10:00');
    await expect(dialog(page).getByText('In your time zone, America/New_York. On the server (Europe/Berlin) it is then Jan 15, 2031, 4:00 PM.')).toBeVisible();
    await dialog(page).getByRole('checkbox', { name: 'Make up for missed runs' }).check();
    await expectAccessible(page);
    await dialog(page).getByRole('button', { name: 'Save' }).click();
    await expect(page.getByRole('row', { name: /Switch prices/ })).toContainText('Once, Jan 15, 2031, 10:00 AM');
    await page.goto('/system/cron');
    await expect(page.getByRole('row', { name: /Switch prices/ })).toContainText('Once, Jan 15, 2031, 10:00 AM');
    await expect(page.getByRole('row', { name: /Move the pictures/ })).toContainText(/Done\s*Does not run again/);
  });
});

test('more settings of PHP and mail', async ({ page, start }) => {
  await start();
  await page.goto('/sites/1/settings?tab=runtime');
  await page.getByText('More for PHP').click();
  await page.getByLabel('Time zone').fill('Berlin');
  await page.getByLabel('Fields a form may have').fill('5000');
  await page.getByRole('checkbox', { name: 'May send mail' }).check();
  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByText('Choose a time zone from the list')).toBeVisible();
  await expectAccessible(page);
  await page.getByLabel('Time zone').fill('Europe/Berlin');
  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByText('You have unsaved changes')).toHaveCount(0);
  const { config } = await (await page.context().request.get('/api/sites/1')).json();
  expect(config).toMatchObject({ mail: true, php: { timezone: 'Europe/Berlin', max_input_vars: 5000 } });
  expect(config.php).not.toHaveProperty('opcache');

  await start({ features: 'none' });
  await page.goto('/sites/1/settings?tab=runtime');
  await expect(page.getByText('More for PHP')).toBeVisible();
  await expect(page.getByRole('checkbox', { name: 'May send mail' })).toHaveCount(0);
});

test('only an admin decides about mail and sees the page with the clock', async ({ page, start }) => {
  await start({ role: 'developer' });
  await page.goto('/sites/1/settings?tab=runtime');
  await expect(page.getByText('More for PHP')).toBeVisible();
  await expect(page.getByRole('checkbox', { name: 'May send mail' })).toHaveCount(0);
  await page.goto('/system/cron');
  await expect(page.getByRole('link', { name: 'Cron', exact: true })).toBeVisible();
  await expect(page.getByRole('link', { name: 'Time and swap' })).toHaveCount(0);
  await page.goto('/system/time');
  await expect(page.getByLabel('Time zone')).toHaveCount(0);
});

test('history: before and after, going back, and a newer change in the way', async ({ page, start }) => {
  await start();
  await page.goto('/sites/1/settings?tab=history');
  const list = page.getByRole('table', { name: 'History of settings' });
  await expect(list.getByRole('row')).toHaveCount(5);
  await list.getByRole('button', { name: 'shop' }).first().click();
  const one = dialog(page, 'Change of shop');
  await expect(one).toContainText('Memory per request (MB)');
  await expect(one).toContainText('add_header X-Shop "1";');
  await expectAccessible(page);
  await one.getByRole('button', { name: 'Go back' }).click();
  const ask = dialog(page, 'Go back to the settings before?');
  await expect(ask).toContainText('Before: 256');
  await expect(ask).toContainText('After: 128');
  await expectAccessible(page);
  await ask.getByRole('button', { name: 'Go back' }).click();
  await identify(page);
  await expect(ask).toHaveCount(0);
  await expect(list.getByRole('row')).toHaveCount(6);
  await expect(list.getByText('Undone')).toBeVisible();

  await list.getByRole('button', { name: 'shop' }).nth(2).click();
  await expect(one).toContainText('Changed again since. Now: 5');
  await expect(one.getByRole('button', { name: 'Go back' })).toHaveCount(0);
  await expect(one).toContainText('You can’t go back from this change here.');
  await page.keyboard.press('Escape');

  await list.getByRole('button', { name: 'Nightly report' }).click();
  await dialog(page).getByRole('button', { name: 'Go back' }).click();
  await ask.getByRole('button', { name: 'Go back' }).click();
  await expect(ask.getByText('Nothing was changed')).toBeVisible();
  await expect(ask).toContainText('Before: *-*-* 05:00:00');
  await expect(ask.getByRole('button', { name: 'Go back' })).toBeDisabled();
});

test('history of everything: filter, links, and rules that still have to be applied', async ({ page, start }) => {
  await start();
  await page.goto('/audit');
  await page.getByRole('link', { name: 'History of settings' }).click();
  await settled(page);
  await expectAccessible(page);
  await page.getByLabel('Kind').selectOption('Panel settings');
  await expect(page).toHaveURL('/audit/history?kind=settings');
  await page.getByRole('button', { name: 'Panel settings' }).click();
  await expect(dialog(page)).toContainText('some_new.setting');
  await expect(dialog(page).getByRole('button', { name: 'Go back' })).toHaveCount(0);
  await page.keyboard.press('Escape');

  await page.goto('/sites/1/cron');
  await page.getByRole('button', { name: 'Actions for Nightly report' }).click();
  await page.getByRole('menuitem', { name: 'History' }).click();
  await expect(page.getByText('Only the changes of one object are shown.')).toBeVisible();
  await expect(page.getByRole('table').getByRole('row')).toHaveCount(2);

  await page.goto('/firewall');
  await page.getByRole('link', { name: 'History' }).click();
  await page.getByRole('button', { name: 'Firewall' }).click();
  await dialog(page).getByRole('button', { name: 'Go back' }).click();
  await expect(dialog(page)).toContainText('You then have a minute to confirm');
  await dialog(page).getByRole('button', { name: 'Go back' }).click();
  await identify(page);
  await expect(page).toHaveURL('/firewall');
  await expect(page.getByRole('button', { name: 'Apply changes' })).toBeVisible();
});

test('a viewer sees the history but can’t go back, a customer sees none', async ({ page, start }) => {
  await start({ role: 'viewer' });
  await page.goto('/audit/history');
  await page.getByRole('button', { name: 'shop' }).first().click();
  await expect(dialog(page)).toContainText('Maintenance mode');
  await expect(dialog(page).getByRole('button', { name: 'Go back' })).toHaveCount(0);
  await start({ role: 'customer' });
  await page.goto('/audit/history');
  await expect(page.getByRole('table')).toHaveCount(0);
});

test('modules: commands word for word, work of every minute, and no word about a restart', async ({ page, start }) => {
  await start({ scripts: 'unplanned' });
  await page.goto('/docker/1?tab=module-minecraft-mods');
  await page.getByRole('button', { name: 'Remove Alex' }).click();
  const change = dialog(page, 'Remove Alex from the game');
  await expect(change.getByText('kick Alex  See you tomorrow', { exact: true })).toBeVisible();
  await expect(change).not.toContainText(/restart|backup/i);
  await expectAccessible(page);
  await change.getByRole('button', { name: 'Apply' }).click();
  // The window of the job may follow, with the same title.
  await expect(change.getByRole('button', { name: 'Apply' })).toHaveCount(0);
  await page.goto('/docker/1?tab=module-minecraft-mods');
  await page.getByRole('button', { name: 'Pause by itself' }).click();
  await expect(dialog(page)).toContainText('every minute');

  await page.goto('/system/components?tab=modules');
  await page.getByRole('button', { name: /^Add module/ }).click();
  await dialog(page).getByLabel('Text of the module').fill('# bulwarkcp-module: 1\n# name: other\n# title: Other\n# summary: Does it.\n# version: 1.0\n# author: Somebody\n# recipes: valheim\n# background: yes\n');
  await dialog(page).getByRole('button', { name: 'Next' }).click();
  await expect(dialog(page)).toContainText('Work on its own');
  await expectAccessible(page);
});

test('the log of a stack is searched on the server', async ({ page, start }) => {
  await start();
  await page.goto('/docker/1?tab=logs');
  await page.getByLabel('Search the log').fill('are 3 of');
  await expect(page.getByText('40 lines')).toBeVisible();
  await page.getByLabel('Search the log').fill('nowhere');
  await expect(page.getByText('No line of the log contains “nowhere”')).toBeVisible();
  await expectAccessible(page);
});

const PAGES = { uptime: '/monitoring/uptime', files: '/sites/1/files', cron: '/sites/1/cron', allcron: '/system/cron', php: '/sites/1/settings?tab=runtime', site: '/sites/1/settings?tab=history', history: '/audit/history', log: '/docker/1?tab=logs' };
for (const [name, path] of Object.entries(PAGES)) {
  test(`${name} fits a phone in the dark`, async ({ page, start }) => {
    await start();
    await useTheme(page, 'dark');
    await page.setViewportSize({ width: 360, height: 780 });
    await page.goto(path);
    await settled(page);
    if (name === 'php') await page.getByText('More for PHP').click();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
    await expectAccessible(page);
  });
}
