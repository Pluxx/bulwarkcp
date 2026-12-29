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
  await page.getByRole('link', { name: 'shop' }).click();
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
  await page.getByRole('button', { name: 'Install: Codex' }).click();
  await expect(page.getByRole('button', { name: 'Remove: Codex' })).toBeEnabled();
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: 'Remove: Claude Code' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Remove' }).click();
  await expect(page.getByRole('button', { name: 'Install: Claude Code' })).toBeVisible();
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
