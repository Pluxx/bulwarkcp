import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test, useTheme } from './fixtures.ts';

async function confirmIdentity(page: Page) {
  const identity = page.getByRole('dialog', { name: /identity|you/i });
  await identity.getByRole('textbox').first().fill('123456');
  await identity.getByRole('button', { name: /confirm/i }).click();
}
const group = (page: Page, name: string) => page.getByRole('region', { name });
const send = (page: Page, method: string, path: string, body?: object) => page.evaluate(async ([method, path, body]) => {
  const { csrf } = (await (await fetch('/api/session')).json()) as { csrf: string };
  await fetch(`/api${path}`, { method, headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf }, body });
}, [method, path, body && JSON.stringify(body)] as const);

test('the studio shows what waits first, and each row leads to its place', async ({ page, start }) => {
  await start({ board: '1' });
  await page.goto('/');
  const nav = page.getByRole('navigation', { name: 'Sections' }).getByRole('link', { name: /^Agents/ });
  await expect(nav).toContainText('2 agents wait for you');
  await nav.click(); // the number leads to what waits
  await expect(page).toHaveURL('/coding/studio');
  await expect(page.getByRole('main').getByRole('heading', { level: 2 })).toHaveText([/^Waits for you/, /^At work/, /^Done in the last day/]);
  const rows = group(page, 'Waits for you').getByRole('listitem');
  await expect(rows).toHaveText([/Voucher field.*Claude Code.*demo.*shop-voucher.*Asks for you/s, /^\s*shop.*Claude Code.*Asks for you/s, /delivery times.*Its console has ended/s, /packages of the blog.*Maybe finished/s]);
  await expect(page.getByRole('main').locator('li').getByRole('button')).toHaveCount(0);

  // The whole row is the link, and a task opens on its board once.
  await rows.first().click({ position: { x: 5, y: 5 } });
  await expect(page.getByRole('dialog', { name: 'Voucher field accepts spaces' })).toBeVisible();
  await expect(page).toHaveURL('/coding/1/board');
  await page.keyboard.press('Escape');
  await expect(page.getByRole('button', { name: 'Voucher field accepts spaces', exact: true })).toBeFocused();
  await page.goBack();
  const working = group(page, 'At work').getByRole('link', { name: 'Faster product search: Open console' });
  await working.press('Enter');
  await expect(page).toHaveURL('/coding/1?console=22');
});

test('the studio follows events and reviews, and says what to do when it is empty', async ({ page, start }) => {
  await start({ board: '1' });
  await page.goto('/coding/studio');
  await settled(page);
  await send(page, 'POST', '/coding/consoles/21/sleep');
  await expect(group(page, 'Waits for you').getByRole('listitem').filter({ hasText: 'Voucher' })).toContainText('Its console has ended');

  await page.route('**/api/coding/studio', (route) => route.fulfill({ json: { items: [] } }));
  await page.reload();
  await expect(page.getByRole('heading', { name: 'Nothing waits for you' })).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('link', { name: 'Go to the workspaces' }).click();
  await expect(page).toHaveURL('/coding');
  await page.route('**/api/coding/studio', (route) => route.fulfill({ status: 500, json: { code: 'internal', message: 'It broke.' } }));
  await page.goto('/coding/studio');
  await expect(page.getByRole('button', { name: /again/i })).toBeVisible({ timeout: 15_000 });
});

test('agents may ask each other: switched on, changed and off, with the keyboard', async ({ page, start }) => {
  await start();
  await page.goto('/coding/1/settings');
  await settled(page);
  await send(page, 'PUT', '/coding/tools/codex');
  await expect(async () => {
    await page.reload();
    const { tools } = await page.evaluate(async () => (await (await fetch('/api/coding/workspaces/1/helpers')).json()) as { tools: string[] });
    expect(tools).toHaveLength(2);
  }).toPass();
  const section = page.getByRole('region', { name: 'Agents may ask each other' });
  await section.getByRole('button', { name: 'Set up helpers' }).press('Enter');
  const on = page.getByRole('dialog', { name: 'Let agents ask each other' });
  await expect(on.getByRole('group', { name: 'review' }).getByLabel('Agent')).toHaveValue('codex'); // Claude Code works here already
  await expect(on.getByRole('group', { name: 'second-opinion' }).getByLabel('Agent')).toHaveValue('claude-code');
  await expect(on).toContainText('uses up the plan or the key');
  await expectAccessible(page);
  await on.getByRole('button', { name: 'Switch on' }).press('Enter');
  await confirmIdentity(page);
  const add = section.getByRole('button', { name: 'Add a helper' });
  await expect(add).toBeFocused();
  await expect(section.getByRole('list', { name: 'Helpers' }).getByRole('listitem')).toHaveText([/review.*Codex.*look for mistakes/s, /second-opinion.*Claude Code.*hard decision/s]);

  await add.press('Enter');
  const form = page.getByRole('dialog', { name: 'Add a helper' });
  await form.getByLabel('Name').fill('review');
  await form.getByLabel('When to ask it').fill('for ideas for tests');
  await form.getByRole('button', { name: 'Add' }).press('Enter');
  await expect(form.getByLabel('Name')).toBeFocused();
  await expect(form.getByText('Another helper has this name.')).toBeVisible();
  await form.getByLabel('Name').fill('Test Ideas');
  await page.keyboard.press('Enter');
  await expect(form.getByText('begin with a letter')).toBeVisible();
  await expectAccessible(page);
  await form.getByLabel('Name').fill('test-ideas');
  await page.keyboard.press('Enter');
  await expect(section.getByRole('listitem').filter({ hasText: 'for ideas for tests' })).toBeVisible();

  await section.getByRole('button', { name: 'Change review' }).click();
  const change = page.getByRole('dialog', { name: 'Change the helper review' });
  await change.getByLabel('Model').fill('gpt-6');
  await change.getByRole('button', { name: 'Save' }).click();
  await expect(section.getByRole('listitem').filter({ hasText: 'review' }).first()).toContainText('Codex, gpt-6');
  await section.getByRole('button', { name: 'Remove test-ideas' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Remove' }).click();
  await expect(add).toBeFocused();
  await section.getByRole('button', { name: 'Switch off' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Switch off' }).click();
  await expect(section.getByRole('button', { name: 'Set up helpers' })).toBeFocused();
});

test('an agent for any company asks for its model', async ({ page, start }) => {
  await start();
  await page.goto('/coding/1/settings');
  await settled(page);
  await send(page, 'PUT', '/coding/tools/pi');
  await expect(async () => {
    await page.reload();
    await page.getByRole('region', { name: 'Agents may ask each other' }).getByRole('button', { name: 'Set up helpers' }).click();
    await expect(page.getByRole('group', { name: 'review' }).getByLabel('Agent')).toHaveValue('pi', { timeout: 500 });
  }).toPass();
  const on = page.getByRole('dialog', { name: 'Let agents ask each other' });
  const review = on.getByRole('group', { name: 'review' });
  await expect(on.getByLabel('Model')).toHaveCount(1);
  await review.getByLabel('Model').fill('flash');
  await on.getByRole('button', { name: 'Switch on' }).click();
  await expect(review.getByText('Name the company and the model')).toBeVisible();
  await expectAccessible(page);
  await review.getByLabel('Model').fill('deepseek/deepseek-flash');
  await on.getByRole('button', { name: 'Switch on' }).click();
  await confirmIdentity(page);
  await expect(page.getByRole('list', { name: 'Helpers' })).toContainText('Pi, deepseek/deepseek-flash');
});

test('without an agent that can be asked, the settings say so', async ({ page, start }) => {
  await start();
  await page.route('**/workspaces/1/helpers', (route) => route.fulfill({ json: { helpers: [], tools: [] } }));
  await page.goto('/coding/1/settings');
  const section = page.getByRole('region', { name: 'Agents may ask each other' });
  await expect(section).toContainText('No agent is installed that could be asked.');
  await expect(section.getByRole('link', { name: 'Install one' })).toHaveAttribute('href', '/coding/settings');
  await expect(section.getByRole('button')).toHaveCount(0);
});

for (const theme of ['light', 'dark'] as const) {
  test(`helpers are accessible and fit a phone, ${theme}`, async ({ page, start }) => {
    await start();
    await useTheme(page, theme);
    await page.setViewportSize({ width: 360, height: 740 });
    await page.goto('/coding/1/settings');
    const section = page.getByRole('region', { name: 'Agents may ask each other' });
    await section.getByRole('button', { name: 'Set up helpers' }).click();
    await expectAccessible(page);
    await page.getByRole('dialog').getByRole('button', { name: 'Switch on' }).click();
    await confirmIdentity(page);
    await expect(section.getByRole('listitem').first()).toBeVisible();
    await section.getByRole('button', { name: 'Add a helper' }).click();
    await expect(page.getByRole('dialog', { name: 'Add a helper' })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= 360 && ![...document.querySelectorAll('main .card, main button, dialog[open] *')].some((e) => e.getBoundingClientRect().right > 360))).toBe(true);
    await expectAccessible(page);
  });
}
