import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test } from './fixtures.ts';

const rows = (page: Page) => page.locator('.xterm-rows');
async function confirmIdentity(page: Page) {
  const identity = page.getByRole('dialog', { name: /identity|you/i });
  await identity.getByRole('textbox').first().fill('123456');
  await identity.getByRole('button', { name: /confirm/i }).click();
}

test('a new workspace gets a console that goes on after leaving it', async ({ page, start }) => {
  await start();
  await page.goto('/coding');
  await page.getByRole('button', { name: 'Create workspace' }).click();
  const create = page.getByRole('dialog', { name: 'Create workspace' });
  await create.getByLabel('Name').fill('My Shop');
  await create.getByRole('button', { name: 'Create workspace' }).click();
  await expect(create).toContainText('lowercase letters');
  await create.getByLabel('Name').fill('shop');
  await create.getByRole('button', { name: 'Create workspace' }).click();
  await page.getByRole('link', { name: 'shop', exact: true }).click();
  await page.getByRole('main').getByRole('button', { name: 'Add console' }).last().click();
  const add = page.getByRole('dialog', { name: 'Add console' });
  await expect(add.getByLabel('Program').getByRole('option')).toHaveText(['Shell', 'Claude Code']); // only what is installed
  await expect(add.getByLabel('Goes to sleep after')).toHaveValue('60');
  await add.getByLabel('Program').selectOption('Shell');
  await expect(add.getByLabel('Goes to sleep after')).toHaveValue('0');
  await add.getByRole('button', { name: 'Add console' }).click();
  await page.getByRole('button', { name: 'Wake up' }).click();
  await confirmIdentity(page);
  await expect(rows(page)).toContainText('current$');
  await page.keyboard.type('hello\r');
  await expect(rows(page)).toContainText('you typed: hello');
  await expectAccessible(page);
  await page.getByRole('link', { name: 'Overview', exact: true }).click(); // nothing is lost, so nothing asks
  await expect(page).toHaveURL(/\/$/);
  await page.goBack();
  await expect(page.getByText('Awake', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Put to sleep' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Put to sleep' }).click();
  await expect(page.getByText('Asleep', { exact: true })).toBeVisible();
});

test('a program copies by itself, and links open', async ({ page, start, context }) => {
  await start();
  await context.route(/^https:\/\/example\.(com|org)\//, (route) => route.fulfill({ body: 'there' }));
  await page.addInitScript(() => {
    const written: string[] = [];
    Object.assign(window, { written });
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: async (text: string) => void written.push(text) } });
  });
  await page.goto('/coding/1');
  await page.getByRole('button', { name: /^(Open|Wake up)$/ }).first().click();
  await confirmIdentity(page);
  await expect(rows(page)).toContainText('current$');
  await page.keyboard.type('mouse\r');
  await expect.poll(() => page.evaluate(() => (window as never as { written: string[] }).written)).toEqual(['größe from a program']);
  await page.keyboard.type('link\r'); // the program still has the mouse
  const line = rows(page).locator('div').filter({ hasText: 'see https' }).last();
  await expect(line).toContainText('this page');
  const click = async (text: string) => {
    const [x, y] = await line.evaluate((row, wanted) => {
      const walk = document.createTreeWalker(row, NodeFilter.SHOW_TEXT);
      while (walk.nextNode()) {
        const at = walk.currentNode.textContent!.indexOf(wanted);
        if (at < 0) continue;
        const range = document.createRange();
        range.setStart(walk.currentNode, at + 2);
        range.setEnd(walk.currentNode, at + 3);
        const { left, top, width, height } = range.getBoundingClientRect();
        return [left + width / 2, top + height / 2];
      }
      throw new Error(`no ${wanted}`);
    }, text) as [number, number];
    await page.mouse.move(x, y, { steps: 3 });
    await page.mouse.click(x, y);
  };
  const shown = context.waitForEvent('page');
  await click('https://example.com');
  await expect(await shown).toHaveURL('https://example.com/a?b=1');
  await page.bringToFront();
  await click('page');
  const ask = page.getByRole('dialog', { name: 'Open this address?' });
  await expect(ask).toContainText('https://example.org/other');
  const hidden = context.waitForEvent('page');
  await ask.getByRole('button', { name: 'Open' }).click();
  await expect(await hidden).toHaveURL('https://example.org/other');
});

test('keys switch between the consoles that are awake', async ({ page, start }) => {
  await start();
  await page.goto('/coding/1');
  const [agent, shell] = [page.getByRole('tab', { name: 'Claude Code' }), page.getByRole('tab', { name: 'Shell' })];
  await page.keyboard.press('Control+Shift+ArrowRight'); // only one is awake
  await expect(agent).toHaveAttribute('aria-selected', 'true');
  await shell.click();
  await page.getByRole('button', { name: 'Wake up' }).click();
  await confirmIdentity(page);
  await expect(rows(page)).toContainText('current$');
  await expect(page.getByText('switches between the consoles')).toBeVisible();
  await page.locator('.xterm-helper-textarea').press('Control+Shift+ArrowRight');
  await expect(agent).toHaveAttribute('aria-selected', 'true');
  await expect(rows(page)).toContainText('current$');
  await expect(page.locator('.xterm-helper-textarea')).toBeFocused();
  await page.keyboard.press('Control+Alt+ArrowLeft');
  await expect(shell).toHaveAttribute('aria-selected', 'true');
  await expect(rows(page)).toContainText('current$');
});

test('tools come and go', async ({ page, start }) => {
  await start();
  await page.goto('/coding');
  await expect(page.getByText('Programs', { exact: true })).toHaveCount(0);
  await page.getByRole('link', { name: 'Programs and settings' }).click();
  await expect(page.getByRole('list', { name: 'From model makers' }).getByRole('listitem')).toHaveCount(4);
  await expect(page.getByRole('list', { name: 'For any model' }).getByRole('listitem')).toHaveText([/OpenCode/, /Pi/]);
  await expect(page.getByRole('button', { name: 'Install: Google Antigravity' })).toBeVisible();
  await page.getByRole('button', { name: 'Install: OpenAI Codex' }).click();
  await expect(page.getByRole('button', { name: 'Remove: OpenAI Codex' })).toBeEnabled();
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: 'Remove: Claude Code' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Remove' }).click();
  await expect(page.getByRole('button', { name: 'Install: Claude Code' })).toBeVisible();
  await page.getByRole('button', { name: 'Remove: OpenAI Codex' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Remove' }).click();
  await expect(page.getByRole('button', { name: 'Install: OpenAI Codex' })).toBeVisible();
  await page.getByRole('main').getByRole('link', { name: 'Agents' }).first().click();
  await page.getByRole('link', { name: 'Choose one' }).click();
  await expect(page).toHaveURL(/\/coding\/settings$/);
});

test('a workspace is deleted only after typing its name', async ({ page, start }) => {
  await start();
  await page.goto('/coding/1');
  await settled(page);
  await page.getByRole('button', { name: 'Delete workspace' }).click();
  const dialog = page.getByRole('dialog', { name: /Delete the workspace demo/ });
  await dialog.getByRole('textbox').fill('demo');
  await dialog.getByRole('button', { name: 'Delete workspace' }).click();
  await confirmIdentity(page);
  await expect(page).toHaveURL(/\/coding$/);
  await expect(page.getByRole('link', { name: 'demo' })).toHaveCount(0);
});

test('the projects of a workspace are managed like the files of a site', async ({ page, start }) => {
  await start();
  await page.goto('/coding/1');
  await page.getByRole('main').getByRole('link', { name: 'Files' }).click();
  await expect(page).toHaveURL(/\/coding\/1\/files$/);
  await expect(page.getByRole('navigation', { name: 'Folder' })).toContainText('Projects');
  await expect(page.getByRole('button', { name: 'From a URL' })).toHaveCount(0);
  await page.getByRole('link', { name: 'shop', exact: true }).click();
  await page.getByRole('link', { name: 'README.md' }).click();
  const editor = page.getByRole('textbox', { name: 'Content of README.md' });
  await editor.fill('# Changed\n');
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('status').filter({ hasText: /^Saved$/ })).toBeVisible();
  await page.getByRole('link', { name: 'Back to the folder' }).click();
  await page.getByRole('button', { name: 'New', exact: true }).click();
  await page.getByRole('menuitem', { name: 'New folder' }).click();
  const create = page.getByRole('dialog', { name: 'New folder' });
  await create.getByLabel('Name').fill('docs');
  await create.getByRole('button', { name: 'Create folder' }).click();
  await expect(page.getByRole('link', { name: 'docs', exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Actions for README.md' }).click();
  await page.getByRole('menuitem', { name: /^Delete(?! for)/ }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click();
  await expect(page.getByRole('link', { name: 'README.md' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Trash' }).click();
  await page.getByRole('dialog', { name: 'Deleted files' }).getByRole('button', { name: 'Restore shop/README.md' }).click();
  await page.keyboard.press('Escape');
  await expect(page.getByRole('link', { name: 'README.md' })).toBeVisible();
  await expectAccessible(page);
});

async function openShell(page: Page) {
  await page.goto('/coding/1?console=12');
  await expect(page.getByRole('tab', { name: 'Shell' })).toHaveAttribute('aria-selected', 'true');
  await page.getByRole('button', { name: 'Wake up' }).click();
  await confirmIdentity(page);
  await expect(rows(page)).toContainText('current$');
}

test('a deploy key is made, shown and deleted', async ({ page, start }) => {
  await start();
  await page.goto('/coding/1');
  await page.getByRole('button', { name: 'Deploy keys' }).click();
  const dialog = page.getByRole('dialog', { name: 'Deploy keys' });
  await dialog.getByLabel('Project').fill('shop');
  await dialog.getByRole('button', { name: 'Create key' }).click();
  await expect(dialog.getByText('ssh-ed25519')).toBeVisible();
  await expectAccessible(page);
  await dialog.getByRole('button', { name: 'Delete key shop' }).click();
  await page.getByRole('dialog', { name: 'Delete the key shop?' }).getByRole('button', { name: 'Delete key' }).click();
  await expect(dialog.getByText('ssh-ed25519')).toHaveCount(0);
});

test('a console gets a name, and starts again', async ({ page, start }) => {
  await start();
  await openShell(page);
  await page.getByRole('button', { name: 'Settings', exact: true }).last().click();
  const dialog = page.getByRole('dialog', { name: 'Console settings' });
  await dialog.getByLabel('Name').fill('Tests');
  await dialog.getByLabel('Goes to sleep after').selectOption('15 minutes');
  await expectAccessible(page);
  await dialog.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByRole('tab', { name: 'Tests' })).toHaveAttribute('aria-selected', 'true');
  await page.keyboard.press('Escape');
  await page.locator('.xterm-helper-textarea').pressSequentially('before\r');
  await expect(rows(page)).toContainText('you typed: before');
  await page.getByRole('button', { name: 'Restart' }).click();
  await page.getByRole('dialog', { name: 'Restart this console?' }).getByRole('button', { name: 'Restart' }).click();
  await expect(rows(page)).not.toContainText('you typed: before');
  await expect(rows(page)).toContainText('current$');
  await page.reload();
  await expect(page.getByRole('tab', { name: 'Tests' })).toHaveAttribute('aria-selected', 'true');
});

test('a file is attached to a console', async ({ page, start }) => {
  await start();
  await openShell(page);
  await page.locator('input[type=file]').setInputFiles({ name: 'Error log.txt', mimeType: 'text/plain', buffer: Buffer.from('boom') });
  await expect(rows(page)).toContainText(/\/srv\/agents\/demo\/work\/uploads\/Error-log-\w+\.txt/);
  await expect(rows(page)).not.toContainText('you typed');
});

test('a message is sent to a console, and can be kept', async ({ page, start }) => {
  await start();
  await openShell(page);
  await page.getByRole('button', { name: 'Message' }).click();
  const box = page.getByLabel('Message to the program');
  await box.fill('run the tests');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await box.press('Control+Enter');
  await expect(rows(page)).toContainText('you typed: run the tests');
  await expect(box).toHaveValue('');
  await page.getByRole('button', { name: 'run the tests', exact: true }).click();
  await expect(box).toHaveValue('run the tests');
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Delete saved prompt: run the tests' }).click();
  await expect(page.getByRole('button', { name: 'run the tests', exact: true })).toHaveCount(0);
});

test('the usage of a subscription shows by the console, on its tab and in the title', async ({ page, start }) => {
  await start();
  await page.goto('/coding/1');
  await expect(page.getByRole('meter', { name: '5 h: 23 %' })).toBeVisible();
  await expect(page.getByRole('meter', { name: 'Week: 41 %' })).toHaveAttribute('aria-valuetext', /Resets /);
  await expect(page.getByRole('tab', { name: 'Claude Code · shop · 41 %' })).toBeVisible();
  await expect(page).toHaveTitle(/^demo · 41 % · /);
  await expectAccessible(page);
});

test('notifications are turned on and off, within the security policy', async ({ page, start }) => {
  await start();
  // Headless browsers have no push service: the subscription is made up, the service worker is real.
  await page.addInitScript(() => {
    const made = { endpoint: 'https://push.example.com/1', getKey: () => new Uint8Array([4, 1, 2]).buffer, unsubscribe: async () => (sessionStorage.removeItem('made'), true) };
    Object.defineProperty(Notification, 'permission', { get: () => 'granted' });
    Notification.requestPermission = async () => 'granted';
    PushManager.prototype.getSubscription = async () => (sessionStorage.getItem('made') ? made : null) as PushSubscription | null;
    PushManager.prototype.subscribe = async () => (sessionStorage.setItem('made', '1'), made) as never;
    // Chromium doesn't show the test what a page with a service worker sends.
    const sent: string[] = [];
    const send = window.fetch;
    window.fetch = async (input, init) => {
      if (input instanceof Request && input.method === 'PUT') sent.push(await input.clone().text());
      return send(input, init);
    };
    Object.assign(window, { sent });
  });
  expect((await page.request.get('/sw.js')).headers()['content-type']).toContain('javascript');
  await page.goto('/coding/settings');
  const toggle = page.getByRole('switch', { name: 'Notify me when an agent waits' });
  await toggle.click();
  await expect.poll(() => page.evaluate(() => (window as never as { sent: string[] }).sent.map((body) => JSON.parse(body)))).toMatchObject([{ endpoint: 'https://push.example.com/1', text: 'Waits for you' }]);
  await expect(toggle).toBeChecked();
  await expectAccessible(page);
  // The account has a switch for each kind, and the choice outlasts the page.
  await page.goto('/account');
  const alerts = page.getByRole('switch', { name: 'Alerts' });
  await expect(page.getByRole('switch', { name: 'Coding agents that wait for me' })).toBeChecked();
  await alerts.click();
  await expect(alerts).toBeChecked();
  await expect.poll(() => page.evaluate(() => (window as never as { sent: string[] }).sent.map((body) => JSON.parse(body)).at(-1))).toMatchObject({ alerts: true, jobs: false });
  await expectAccessible(page);
  await page.goto('/coding/settings');
  await expect(toggle).toBeChecked();
  await toggle.click();
  await expect(toggle).not.toBeChecked();
});

test('a console that runs has a box with its screen, which opens it', async ({ page, start }) => {
  await start();
  await page.goto('/coding');
  const box = page.getByRole('listitem').filter({ hasText: 'Running for' });
  await expect(box).toHaveCount(1);
  await expect(box).toContainText('I changed the checkout');
  await expect(box).toContainText(/Running for 2 h 0\d min/);
  await expectAccessible(page);
  await box.getByRole('link', { name: 'Open Claude Code · shop in demo' }).click();
  await confirmIdentity(page);
  await expect(rows(page)).toContainText('current$');
});

test('a waiting agent gets its answer in the box, and the menu counts it', async ({ page, start }) => {
  await start();
  await page.goto('/coding');
  await expect(page.getByRole('navigation').getByRole('link', { name: /^Agents\s+1 agent waits for you$/ })).toBeVisible();
  await page.getByLabel('Answer Claude Code · shop').fill('Yes, go on');
  await page.getByRole('button', { name: 'Send' }).click();
  await confirmIdentity(page);
  await expect(page.getByLabel('Answer Claude Code · shop')).toHaveCount(0);
  await expect(page.getByRole('listitem').filter({ hasText: 'Running for' })).toContainText('Working');
  await expect(page.getByRole('navigation').getByRole('link', { name: 'Agents', exact: true })).toBeVisible();
});

test('a project is cloned, and an agent begins with a task', async ({ page, start }) => {
  await start();
  await page.goto('/coding/1');
  await page.getByRole('button', { name: 'Clone project' }).click();
  const clone = page.getByRole('dialog', { name: 'Clone project' });
  await clone.getByLabel('Address of the repository').fill('git@github.com:me/blog.git');
  await expect(clone.getByLabel('Folder')).toHaveValue('blog');
  await expectAccessible(page);
  await clone.getByRole('button', { name: 'Clone', exact: true }).click();
  await expect(clone).toHaveCount(0);
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: 'Add console' }).first().click();
  const add = page.getByRole('dialog', { name: 'Add console' });
  await add.getByLabel('Folder of the project').fill('blog');
  await add.getByLabel('First task').fill('Fix the tests');
  await add.getByRole('button', { name: 'Add console' }).click();
  await expect(page.getByRole('tab', { name: 'Claude Code · blog' })).toBeVisible();
  await expect.poll(async () => (await page.request.get('/api/coding/workspaces/1/git')).json()).toContain('blog'); // the clone is over
  await page.goto('/coding/1/changes');
  await expect(page.getByLabel('Project').getByRole('option')).toHaveText(['shop', 'blog']);
});

test('changes are looked at, discarded, committed and pushed', async ({ page, start }) => {
  await start();
  await page.goto('/coding/1/changes');
  const files = page.getByRole('list', { name: 'Changed files' });
  await expect(files.getByRole('listitem')).toHaveCount(3);
  await files.getByRole('button', { name: 'README.md Changed' }).click();
  await expect(page.getByRole('region', { name: 'Changes in README.md' })).toContainText('new line in README.md');
  await expectAccessible(page);
  await files.getByRole('button', { name: 'Discard: src/old.js' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Discard' }).click();
  await confirmIdentity(page);
  await expect(files.getByRole('listitem')).toHaveCount(2);
  await expect(page.getByRole('button', { name: 'Push' })).toBeDisabled();
  await page.getByLabel('What changed').fill('Tidy up');
  await page.getByRole('button', { name: 'Commit' }).click();
  await expect(page.getByText('Nothing has changed since the last commit.')).toBeVisible();
  await expect(page.getByText('1 commit to push')).toBeVisible();
  await page.getByRole('button', { name: 'Push' }).click();
  await expect(page.getByText('1 commit to push')).toHaveCount(0);
});

test('the files of a project go back to a restore point', async ({ page, start }) => {
  await start();
  await page.goto('/coding/1/changes');
  const points = page.getByRole('list', { name: 'Restore points' }).getByRole('listitem');
  await expect(points).toHaveText([/Before a console started/]);
  await page.getByRole('button', { name: 'Keep now' }).click();
  await confirmIdentity(page);
  await expect(points).toHaveText([/By hand/, /Before a console started/]);
  await expectAccessible(page);
  await points.last().getByRole('button').click();
  await page.getByRole('dialog').getByRole('button', { name: 'Go back' }).click();
  await expect(points).toHaveText([/Before going back/, /By hand/, /Before a console started/]);
  await expect(page.getByText('Nothing has changed since the last commit.')).toBeVisible();
});

test('a second agent gets a branch in its own folder, and caches are cleaned', async ({ page, start }) => {
  await start();
  await page.goto('/coding/1/changes');
  await page.getByRole('button', { name: 'Parallel branch' }).click();
  const dialog = page.getByRole('dialog', { name: 'Parallel branch' });
  await dialog.getByLabel('Name of the branch').fill('fix/cart');
  await expectAccessible(page);
  await dialog.getByRole('button', { name: 'Create branch' }).click();
  await confirmIdentity(page);
  await expect(page.getByLabel('Project')).toHaveValue('shop-fix-cart');
  await page.goto('/coding/1');
  await page.getByRole('button', { name: 'Delete caches' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Delete caches' }).click();
  await expect(page.getByRole('button', { name: 'Delete caches' })).toHaveCount(0);
  await expect(page.getByText('on the disk')).toBeVisible();
});

test('an agent gets a planned task with a limit', async ({ page, start }) => {
  await start();
  await page.goto('/coding/1');
  await page.getByRole('button', { name: 'Plan a task' }).click();
  const dialog = page.getByRole('dialog', { name: 'Planned task' });
  await dialog.getByLabel('Task', { exact: true }).fill('Update the packages on a branch');
  await dialog.getByLabel('Sunday').uncheck();
  await dialog.getByLabel('At', { exact: true }).fill('06:15');
  await expectAccessible(page);
  await dialog.getByRole('button', { name: 'Save' }).click();
  await confirmIdentity(page);
  await page.getByRole('button', { name: 'Task is planned' }).click();
  await expect(dialog.getByLabel('At', { exact: true })).toHaveValue('06:15');
  await expect(dialog.getByLabel('Sunday')).not.toBeChecked();
});

test('instructions and variables count for the whole workspace', async ({ page, start }) => {
  await start();
  await page.goto('/coding/1/settings');
  await expect(page.getByText('doesn’t read these: Codex')).toBeVisible();
  await page.getByLabel('Instructions', { exact: true }).fill('Use tabs.');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await confirmIdentity(page);
  await expect(page.getByRole('status').filter({ hasText: 'Saved' })).toBeVisible();
  await page.getByLabel('Name', { exact: true }).fill('mail_key');
  await page.getByLabel('Value', { exact: true }).fill('s3cret');
  await page.getByRole('button', { name: 'Save variable' }).click();
  const names = page.getByRole('list', { name: 'Variables' });
  await expect(names).toContainText('MAIL_KEY');
  await expect(page.getByLabel('Value', { exact: true })).toHaveValue('');
  await names.getByRole('button', { name: 'Delete SHOP_API_KEY' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click();
  await expect(names.getByRole('listitem')).toHaveCount(1);
});
