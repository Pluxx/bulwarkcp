import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test } from './fixtures.ts';

const PAGE = '/docker/1?tab=module-minecraft-mods';
const dialog = (page: Page, name: string | RegExp) => page.getByRole('dialog', { name });
async function identify(page: Page) {
  await dialog(page, 'Confirm it’s you').getByLabel('Code from your authenticator app').fill('123456');
  await page.keyboard.press('Enter');
}
/** What the page sends. Playwright does not see the body of a fetch(new Request()). */
async function sentBodies(page: Page) {
  const bodies: Record<string, unknown>[] = [];
  await page.exposeFunction('keepBody', (text: string) => void bodies.push(JSON.parse(text)));
  await page.addInitScript(() => {
    const original = window.fetch;
    window.fetch = async (input, init) => {
      const text = input instanceof Request && input.method === 'POST' ? await input.clone().text() : '';
      if (text) await (window as unknown as { keepBody: (text: string) => Promise<void> }).keepBody(text);
      return original(input, init);
    };
  });
  return bodies;
}
const SLOW = { timeout: 15_000 };
const script = (name: string, version: string, hosts: string) => `# bulwarkcp-module: 1\n# name: ${name}\n# title: Mods and plugins\n# summary: Finds plugins.\n# version: ${version}\n# author: Somebody\n# recipes: minecraft-java\n# hosts: ${hosts}\n`;

test('backups of a stack: schedule, a backup now and the way back', async ({ page, start }) => {
  const bodies = await sentBodies(page);
  await start({ scripts: 'unplanned' });
  await page.goto('/docker/1?tab=backups');
  await expect(page.getByText('This stack has no backups.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Back up now' })).toHaveCount(0);
  await expect(page.getByRole('checkbox', { name: 'Stop the stack while it is copied' })).toBeChecked();
  await page.getByLabel('Daily', { exact: true }).fill('0');
  await page.getByRole('button', { name: 'Save schedule' }).click();
  await expect(page.getByText('Enter 1 to 365.')).toBeVisible();
  await page.getByLabel('Daily', { exact: true }).fill('5');
  await page.getByRole('button', { name: 'Save schedule' }).click();
  await expect(page.getByText('Schedule saved')).toBeVisible();
  expect(await (await page.context().request.get('/api/stacks/1/backup-plan')).json()).toMatchObject({ target_id: 1, keep_daily: 5, stop: true, enabled: true });

  await expect(page.getByRole('button', { name: /^Restore the backup from/ })).toHaveCount(4);
  await page.getByRole('button', { name: 'Back up now' }).click();
  await dialog(page, 'Back up minecraft now?').getByRole('button', { name: 'Stop and back up' }).click();
  await expect(page.getByRole('button', { name: /^Restore the backup from/ })).toHaveCount(5, SLOW);

  // The oldest one has no settings.
  await page.getByRole('button', { name: /^Restore the backup from/ }).last().click();
  const restore = dialog(page, 'Restore a backup of minecraft');
  await expect(restore).toContainText('snapshot e3f1905b');
  await expect(restore.getByRole('checkbox')).toHaveCount(0);
  await restore.getByRole('button', { name: 'Cancel' }).click();
  await page.getByRole('button', { name: /^Restore the backup from/ }).nth(1).click();
  await expect(restore).toContainText('A safety copy of the current state is made first.');
  await restore.getByRole('checkbox', { name: 'Also settings of that day' }).check();
  await expectAccessible(page);
  await restore.getByRole('button', { name: 'Replace with this backup' }).click();
  await identify(page);
  await expect(restore).toHaveCount(0);
  expect(bodies).toContainEqual({ snapshot: expect.any(String), settings: true });
});

test('a module: search with the keyboard, install, and back', async ({ page, start }) => {
  const bodies = await sentBodies(page);
  await start();
  await page.goto('/docker/1');
  await page.getByRole('link', { name: 'Mods and plugins' }).click();
  const link = page.getByRole('link', { name: /^LuckPerms/ });
  await expect(link).toHaveAttribute('rel', /noopener/);
  await expect(link).toHaveAccessibleName(/opens modrinth\.com in a new tab, outside of the panel/);
  await page.getByLabel('Search Modrinth').fill('map');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('heading', { name: 'Plugins for Paper 1.21.8' })).toBeVisible();
  expect(bodies).toContainEqual({ language: 'en', action: 'search', args: { q: 'map', kind: 'mod' } });
  const region = page.getByRole('region', { name: 'Mods and plugins', exact: true });
  await expect(region).toBeFocused();
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Add: BlueMap' }).click();
  const change = dialog(page, 'Add BlueMap');
  await expect(change).toContainText('A backup is made first.');
  await expect(change).toContainText('+ Zz9yX8wV:aB3dE5fG'); // from the panel, not from the module
  await expect(change.getByRole('checkbox')).toHaveCount(0);
  await change.getByRole('button', { name: 'Apply', exact: true }).click();
  await expect(change).toContainText('The log stays under Jobs.'); // now the window of the job
  await expect(page.getByRole('button', { name: 'Add: BlueMap', includeHidden: true })).toHaveCount(0, SLOW); // the page read itself again
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: 'Back to the start' }).click();
  await expect(page.getByRole('heading', { name: 'Installed' })).toBeVisible();
  await expect(region).toBeFocused();
  await expect(page.getByRole('button', { name: 'Back to the start' })).toHaveCount(0);
});

test('a change without backups needs a decision, and a proposal that changed is shown again', async ({ page, start }) => {
  await start({ scripts: 'unplanned' });
  await page.goto(PAGE);
  await page.getByRole('button', { name: 'Check for updates' }).click();
  await page.getByRole('button', { name: 'Update: LuckPerms' }).click();
  const update = dialog(page, 'Update LuckPerms');
  const confirm = update.getByRole('button', { name: 'Apply', exact: true });
  await expect(confirm).toBeDisabled();
  await expectAccessible(page);
  await update.getByRole('checkbox', { name: 'Go on without a backup' }).check();
  await confirm.click();
  await expect(dialog(page, 'Update LuckPerms').getByText('The log stays under Jobs.', { exact: false })).toBeVisible(); // refused without the decision
  await page.goto(PAGE);
  await page.getByRole('button', { name: 'Remove: Chunky' }).click();
  await dialog(page, 'Remove Chunky').getByRole('link', { name: 'Set up backups' }).click();
  await expect(page.getByRole('heading', { name: 'Backups of minecraft' })).toBeVisible();
  await expect(page.getByRole('dialog')).toHaveCount(0);

  await start({ scripts: 'changed' });
  await page.goto(PAGE);
  await page.getByLabel('Search Modrinth').fill('map');
  await page.keyboard.press('Enter');
  await page.getByRole('button', { name: 'Add: BlueMap' }).click();
  const install = dialog(page, 'Add BlueMap');
  await expect(install).toContainText('New: BlueMap 5.14-beta');
  await install.getByRole('button', { name: 'Apply', exact: true }).click();
  await expect(install).toContainText('The proposal has changed in the meantime.');
  await expect(install).not.toContainText('beta');
});

test('lists that the API leaves out, a refusal, and a schedule that went away meanwhile', async ({ page, start }) => {
  await start();
  await page.goto(PAGE);
  await page.getByLabel('Search Modrinth').fill('nothing like this');
  await page.keyboard.press('Enter');
  await expect(page.getByText('Nothing found that fits this server')).toBeVisible();
  await page.getByRole('button', { name: 'Back', exact: true }).click();
  await page.getByRole('button', { name: 'Change Minecraft version' }).click();
  await page.getByLabel('Minecraft version').selectOption('1.21.8');
  await page.getByRole('button', { name: 'Continue' }).click();
  await expect(page.getByRole('alert')).toContainText('The server already uses this version');
  await expect(page.getByRole('button', { name: 'Try again' })).toHaveCount(0);

  await page.getByLabel('Minecraft version').selectOption('1.21.10');
  await page.getByRole('button', { name: 'Continue' }).click();
  await expect(page.getByText('No version found')).toBeVisible();
  await page.getByRole('button', { name: 'Go on without them' }).click();
  const change = dialog(page, 'Set Minecraft to 1.21.10');
  await expect(change.getByRole('checkbox')).toHaveCount(0);
  const { csrf } = await (await page.context().request.get('/api/session')).json();
  const plan = await (await page.context().request.get('/api/stacks/1/backup-plan')).json();
  const { target_id, hour, keep_daily, keep_weekly, keep_monthly, stop } = plan;
  expect((await page.context().request.put('/api/stacks/1/backup-plan', { headers: { 'X-CSRF-Token': csrf }, data: { target_id, hour, keep_daily, keep_weekly, keep_monthly, stop, enabled: false } })).status()).toBe(200);
  await change.getByRole('button', { name: 'Apply', exact: true }).click();
  await expect(change.getByRole('checkbox', { name: 'Go on without a backup' })).not.toBeChecked();
});

test('a module that fails says why, and can be asked again', async ({ page, start }) => {
  await start({ scripts: 'broken' });
  await page.goto(PAGE);
  await expect(page.getByRole('alert')).toContainText('The module stopped with an error in line 42.');
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Try again' }).click();
  await page.getByLabel('Search Modrinth').fill('offline');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('alert')).toContainText('api.modrinth.com did not answer in time.');
  await expect(page.getByRole('heading', { name: 'Installed' }), 'the page stays').toBeVisible();
  await expect(page.getByRole('button', { name: 'Try again' })).toBeInViewport();
});

test('the owner adds, updates, takes back and removes a module', async ({ page, start }) => {
  await start({ scripts: 'none' });
  await page.goto('/system/components?tab=modules');
  await page.getByRole('button', { name: 'Add module' }).click();
  const add = dialog(page, 'Add a module');
  await add.getByRole('button', { name: 'Next' }).click();
  await expect(add.getByText('Choose a file or paste its text.')).toBeVisible();
  await add.getByLabel('Text of the module').fill('print("hi")');
  await add.getByRole('button', { name: 'Next' }).click();
  await expect(add.getByText('so this is no module')).toBeVisible();
  await add.locator('input[type=file]').setInputFiles({ name: 'mods.star', mimeType: 'text/plain', buffer: Buffer.from(script('mods', '1.0.0', 'api.modrinth.com')) });
  await add.getByRole('button', { name: 'Next' }).click();
  await expect(add.getByRole('heading', { name: 'Check before you agree' })).toBeFocused();
  for (const part of ['Somebody', 'nobody has checked it', 'Minecraft Java', 'api.modrinth.com', 'but no passwords', 'until somebody confirms it']) await expect(add).toContainText(part);
  await expect(add).toContainText(/[0-9a-f]{64}/);
  await expect(add.getByText('New', { exact: true })).toHaveCount(0);
  await expectAccessible(page);
  await add.getByRole('button', { name: 'Agree and add' }).click();
  await identify(page);
  await expect(page.getByText('Version 1.0.0')).toBeVisible(SLOW);
  await page.keyboard.press('Escape');

  await page.getByRole('button', { name: 'Update Mods and plugins' }).click();
  const update = dialog(page, 'Update Mods and plugins');
  const next = async (text: string) => {
    await update.getByLabel('Text of the module').fill(text);
    await update.getByRole('button', { name: 'Next' }).click();
  };
  await next(script('mods', '1.0.0', 'api.modrinth.com'));
  await expect(update.getByText('Exactly this file is installed already.')).toBeVisible();
  await next(script('other', '1.0.0', 'api.modrinth.com'));
  await expect(update.getByText('not the one you want to update')).toBeVisible();
  await next(script('mods', '1.1.0', 'api.modrinth.com, evil.example'));
  await expect(update.getByRole('listitem').filter({ hasText: 'evil.example' })).toContainText('New');
  await expect(update.getByText('1.0.0 is replaced by 1.1.0')).toBeVisible();
  await update.getByRole('button', { name: 'Agree and update' }).click();
  await expect(page.getByText('Version 1.1.0')).toBeVisible(SLOW);
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: 'Back to 1.0.0: Mods and plugins' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Go back' }).click();
  await expect(page.getByText('Version 1.0.0')).toBeVisible(SLOW);
  await page.getByRole('button', { name: 'Remove Mods and plugins' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Remove module' }).click();
  await expect(page.getByText('No modules yet')).toBeVisible(SLOW);
});

test('an admin sees modules but cannot change them', async ({ page, start }) => {
  await start({ role: 'admin' });
  await page.goto('/system/components?tab=modules');
  await settled(page);
  await expect(page.getByText('Used by one stack')).toBeVisible();
  await expect(page.getByRole('button', { name: /^(Add module|Update|Remove|Back to)/ })).toHaveCount(0);
});

const PLAYERS = '/docker/1?tab=module-minecraft-players';

test('an action without a restart: no warning about one, and the answer of the console is shown', async ({ page, start }) => {
  await start({ players: '3' });
  await page.goto(PLAYERS);
  await page.getByRole('button', { name: 'Kick: Alex', exact: true }).click();
  const kick = dialog(page, 'Kick Alex');
  await expect(kick).toContainText('minecraft:kick Alex');
  await expect(kick).not.toContainText(/restart|backup/i);
  await kick.getByRole('button', { name: 'Apply', exact: true }).click();
  await expect(kick.getByText('Kicked Alex: Kicked by an operator')).toBeVisible(SLOW);
  await expectAccessible(page);
  await page.keyboard.press('Escape');
  await expect(page.getByRole('button', { name: 'Kick: Alex', exact: true })).toHaveCount(0);
  // A name that may be wrong can't be unbanned from its row.
  await expect(page.getByRole('row', { name: /this name may be wrong/ }).getByRole('button')).toHaveCount(0);
  await expect(page.getByText('<b>Stole</b> {name} [link](https://evil.example)')).toBeVisible();
  await expect(page.getByText('The server doesn’t tell who is an operator.', { exact: false })).toBeVisible();

  await page.getByRole('button', { name: 'Playing time' }).click();
  await page.getByRole('button', { name: 'Remove: Alex', exact: true }).click();
  const remove = dialog(page, 'Remove the limit: Alex');
  await expect(remove).toContainText('What was counted is deleted.');
  await expect(remove.getByRole('button', { name: 'Apply', exact: true })).toHaveClass(/btn-danger/);
});

test('an action of a stack that stands still offers to start it', async ({ page, start }) => {
  await start({ confirm: 'off' });
  await page.goto(PAGE);
  await page.getByRole('button', { name: 'Remove Alex' }).click();
  const kick = dialog(page, 'Remove Alex from the game');
  const { csrf } = await (await page.context().request.get('/api/session')).json();
  expect((await page.context().request.post('/api/stacks/1/action', { headers: { 'X-CSRF-Token': csrf }, data: { action: 'stop' } })).status()).toBe(202);
  await expect(page.getByRole('button', { name: 'Start', exact: true, includeHidden: true })).toHaveCount(1, SLOW); // it stopped behind the dialog
  await kick.getByRole('button', { name: 'Apply', exact: true }).click();
  await expect(kick).toHaveCount(0);
  const alert = page.getByRole('alert').filter({ hasText: 'The stack has to run for this.' });
  await expect(alert).toBeVisible();
  await expectAccessible(page);
  await alert.getByRole('button', { name: 'Start stack' }).click();
  await expect(alert).toHaveCount(0, SLOW);
  await page.getByRole('button', { name: 'Remove Alex' }).click();
  await expect(kick).toBeVisible();
});

for (const players of ['0', '3', '200']) {
  test(`${players} players: every page fits a phone, and long lists can be searched`, async ({ page, start }) => {
    await page.setViewportSize({ width: 360, height: 780 });
    await start({ players });
    await page.goto(PLAYERS);
    for (const [button, heading] of [['Players', `Playing now: ${players}`], ['Playing time', 'Limits'], ['Worlds', 'Worlds']] as const) {
      await page.getByRole('region', { name: 'Players and worlds', exact: true }).getByRole('button', { name: button, exact: true }).click();
      await expect(page.getByRole('heading', { name: heading, exact: true })).toBeVisible();
      await settled(page);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
      const wide = await page.locator('main .card [role="region"]').evaluateAll((list) => list.filter((one) => one.scrollWidth > one.clientWidth + 1).map((one) => one.getAttribute('aria-label')));
      expect(wide, 'tables that have to be scrolled sideways').toEqual([]);
      await expectAccessible(page);
    }
    await page.getByRole('button', { name: 'Players', exact: true }).click();
    const online = page.getByRole('region', { name: `Playing now: ${players}` });
    if (players !== '200') return void (await expect(page.getByRole('searchbox')).toHaveCount(0));
    await expect(online.getByRole('button', { name: /^Kick/ })).toHaveCount(50);
    await page.getByRole('button', { name: 'Show 50 more' }).first().click();
    await expect(online.getByRole('button', { name: /^Kick/ })).toHaveCount(100);
    await expect(online.getByRole('button', { name: 'Kick: Alex_50', exact: true })).toBeFocused();
    await page.getByRole('searchbox', { name: 'Search this list' }).first().fill('alex_199');
    await expect(online.getByRole('button', { name: /^Kick/ })).toHaveCount(1);
  });
}

test('chat in the log of a stack: plain text that fits a phone', async ({ page, start }) => {
  await page.setViewportSize({ width: 360, height: 780 });
  await start();
  await page.goto('/docker/1?tab=logs');
  await page.getByRole('searchbox', { name: 'Search the log' }).fill('Alex');
  const log = page.getByRole('region', { name: 'Log of minecraft' });
  await expect(log.getByText('<script>alert(1)</script>', { exact: false }).first()).toBeVisible();
  await expect(log).not.toContainText('players online');
  expect(await log.evaluate((one) => one.scrollWidth - one.clientWidth)).toBeLessThanOrEqual(1);
});
