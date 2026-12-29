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
