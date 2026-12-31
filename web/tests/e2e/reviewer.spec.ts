import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test, useTheme } from './fixtures.ts';

async function confirmIdentity(page: Page) {
  const identity = page.getByRole('dialog', { name: /identity|you/i });
  await identity.getByRole('textbox').first().fill('123456');
  await identity.getByRole('button', { name: /confirm/i }).click();
}
async function switchOn(page: Page, more: Record<string, unknown> = {}) {
  await page.goto('/coding/1/settings');
  await page.getByRole('button', { name: 'Switch on' }).click();
  const dialog = page.getByRole('dialog', { name: 'Switch on the reviewer' });
  await dialog.getByRole('textbox', { name: 'API key' }).fill(String(more.key ?? 'sk-ant-1'));
  if (more.daily) {
    await dialog.getByText('More settings').click();
    await dialog.getByLabel('Most checks a day').fill(String(more.daily));
  }
  await dialog.getByRole('button', { name: 'Switch on' }).click();
  await confirmIdentity(page);
  await expect(page.getByRole('button', { name: 'Change' })).toBeVisible();
}
const panel = (page: Page) => page.getByRole('region', { name: 'Reviewer' });
async function check(page: Page) {
  await page.goto('/coding/1/changes');
  await panel(page).getByRole('button', { name: 'Have it checked' }).click();
  await expect(page.getByRole('heading', { name: '3 findings' })).toBeVisible({ timeout: 15_000 });
}
const fits = (page: Page) => page.evaluate(() => document.documentElement.scrollWidth <= 360 && ![...document.querySelectorAll('main .card, main button, main label, dialog[open] *')].some((e) => e.getBoundingClientRect().right > 360));

test('the reviewer is switched on, changed and off, with the keyboard', async ({ page, start }) => {
  await start();
  await page.goto('/coding/1/settings');
  await settled(page);
  await page.getByRole('button', { name: 'Switch on' }).press('Enter');
  const dialog = page.getByRole('dialog', { name: 'Switch on the reviewer' });
  await expect(dialog.getByLabel('Agent')).toBeFocused();
  await expect(dialog.getByLabel('Agent').getByRole('option')).toHaveText(['Claude Code']);
  await expect(dialog).toContainText('Not installed: Codex, OpenCode, Antigravity, Mistral Vibe, Pi.');
  await expect(dialog.getByLabel('Model')).toHaveValue('sonnet');
  await expect(dialog).toContainText('goes to Anthropic');
  await expect(dialog.getByRole('link', { name: /console\.anthropic\.com/ })).toHaveAttribute('rel', 'noopener noreferrer');
  const key = dialog.getByRole('textbox', { name: 'API key' });
  await dialog.getByRole('button', { name: 'Switch on' }).press('Enter');
  await expect(key).toBeFocused();
  await expect(key).toHaveAccessibleDescription(/Enter the API key\./);
  await key.fill('sk-ant-1');
  await expect(dialog.getByLabel('Most checks a day')).toHaveCount(0);
  await dialog.getByText('More settings').click();
  await dialog.getByLabel('Most checks a day').fill('500');
  const focus = dialog.getByLabel('What it looks for');
  await expect(focus).toHaveValue(/^Mistakes that break something/);
  await focus.fill('Only typos');
  await dialog.getByRole('button', { name: 'Back to the default' }).click();
  await expect(focus).toHaveValue(/^Mistakes that break something/);
  await dialog.getByText('More settings').click();
  await expect(dialog.getByLabel('Most checks a day')).toHaveCount(0);
  await key.press('Enter'); // the part with the error opens
  await expect(dialog.getByLabel('Most checks a day')).toBeFocused();
  await expect(dialog.getByText('Enter a whole number from 1 to 100.')).toBeVisible();
  await expectAccessible(page);
  await page.setViewportSize({ width: 360, height: 740 });
  expect(await fits(page)).toBe(true);
  await dialog.getByLabel('Most checks a day').fill('5');
  await page.keyboard.press('Enter');
  await confirmIdentity(page);
  const change = page.getByRole('button', { name: 'Change' });
  await expect(change).toBeFocused();
  await expect(page.getByText('0 of 5 today')).toBeVisible();
  await expectAccessible(page);

  await page.keyboard.press('Enter');
  const again = page.getByRole('dialog', { name: 'Change the reviewer' });
  await again.getByLabel('Model').selectOption('haiku');
  await expect(again.getByRole('textbox', { name: 'API key' })).toHaveValue('');
  await again.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByText('Haiku', { exact: true })).toBeVisible();

  await page.getByRole('button', { name: 'Switch off' }).click();
  const off = page.getByRole('dialog', { name: 'Switch off the reviewer?' });
  await expect(off).toContainText('API key');
  await off.getByRole('button', { name: 'Switch off' }).click();
  await expect(page.getByRole('button', { name: 'Switch on' })).toBeFocused();
});

/** On the page of the tools. */
async function install(page: Page, name: string) {
  await page.getByRole('button', { name: `Install: ${name}` }).click();
  await expect(page.getByRole('button', { name: `Remove: ${name}` })).toBeVisible({ timeout: 15_000 });
  await page.keyboard.press('Escape'); // the window with the log
  await expect(page.getByRole('dialog')).toHaveCount(0);
}

test('another agent needs a key and a model of its own', async ({ page, start }) => {
  test.slow();
  await start();
  await page.goto('/coding/settings');
  await install(page, 'OpenAI Codex');
  await install(page, 'OpenCode');
  await switchOn(page, { daily: 7 });
  await page.getByRole('button', { name: 'Change' }).click();
  const dialog = page.getByRole('dialog', { name: 'Change the reviewer' });
  const [agent, model, key, save] = [dialog.getByLabel('Agent'), dialog.getByLabel('Model'), dialog.getByRole('textbox', { name: 'API key' }), dialog.getByRole('button', { name: 'Save' })];
  await expect(key).toHaveAccessibleDescription(/Leave empty to keep it/);
  await key.fill('typed-for-anthropic');
  await dialog.getByText('More settings').click();
  await dialog.getByLabel('What it looks for').fill('Only typos');
  await expect(dialog.getByLabel('Most money')).toBeVisible();

  await agent.selectOption('Codex');
  await expect(key).toHaveValue('');
  await expect(key).toHaveAccessibleName('API key from OpenAI');
  await expect(key).toHaveAccessibleDescription(/stored key isn’t handed on, so OpenAI needs/);
  await expect(model).toHaveValue('gpt-5.5');
  await expect(model).toHaveAccessibleDescription(/gpt-5\.5-mini/);
  await expect(dialog.getByLabel('Most money')).toHaveCount(0);
  await expect(dialog).toContainText('Codex can’t stop at an amount of money.');
  await expect(dialog).toContainText('goes to OpenAI.');
  await expect(dialog.getByLabel('Most checks a day')).toHaveValue('7');
  await expect(dialog.getByLabel('What it looks for')).toHaveValue('Only typos');
  await save.click();
  await expect(key).toBeFocused();
  await agent.selectOption('Claude Code'); // back to the one in use
  await expect(key).toHaveAccessibleDescription(/^Leave empty to keep it/);
  await expect(model).toHaveValue('sonnet');

  await agent.selectOption('OpenCode');
  await expect(dialog.getByLabel('Provider')).toHaveValue('anthropic');
  await dialog.getByLabel('Provider').selectOption('OpenRouter');
  await expect(dialog).toContainText('OpenRouter passes it on to the maker of the model.');
  await expect(dialog.getByRole('link', { name: /openrouter\.ai\/keys/ })).toHaveAttribute('href', 'https://openrouter.ai/keys');
  await expect(model).toHaveAccessibleDescription('The exact name, as OpenRouter lists it.');
  await key.fill('sk-or-1');
  await save.click();
  await expect(model).toBeFocused();
  await expect(model).toHaveAccessibleDescription(/^Enter the name of the model\./);
  await expectAccessible(page);
  await page.setViewportSize({ width: 360, height: 740 });
  expect(await fits(page)).toBe(true);
  await model.fill('some-maker/a-model-with-a-rather-long-name-that-has-to-wrap-on-a-phone');
  await save.click(); // who it is was confirmed a moment ago
  const summary = page.getByRole('region', { name: 'Reviewer' });
  await expect(summary).toContainText(/Agent\s*OpenCode\s*Provider\s*OpenRouter\s*Model\s*some-maker\/a-model/);
  await expect(summary).toContainText('0 of 7 today');
  expect(await fits(page)).toBe(true);
  await page.getByRole('button', { name: 'Change' }).click();
  await expect(key).toHaveAccessibleDescription(/^Leave empty to keep it/);
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await check(page);
  await expect(page.getByText('Cost not reported')).toBeVisible();
  expect(await fits(page)).toBe(true);
});

test('without an agent there is a way to install one', async ({ page, start }) => {
  await start();
  await page.goto('/coding/settings');
  await page.getByRole('button', { name: 'Remove: Claude Code' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Remove' }).click();
  await expect(page.getByRole('button', { name: 'Install: Claude Code' })).toBeVisible();
  await page.goto('/coding/1/settings');
  await expect(page.getByText('The reviewer needs a coding agent, and none is installed yet.')).toBeVisible();
  await expect(panel(page).getByRole('button', { name: 'Switch on' })).toHaveCount(0);
  await panel(page).getByRole('link', { name: 'Install one' }).click();
  await expect(page).toHaveURL(/\/coding\/settings$/);
  // Installed meanwhile: the settings know it at once.
  await install(page, 'Pi');
  await page.goBack();
  await panel(page).getByRole('button', { name: 'Switch on' }).click();
  await expect(page.getByRole('dialog').getByLabel('Agent')).toHaveValue('pi');
});

test('a check runs, stops and ends with findings that go to the agent', async ({ page, start }) => {
  await start();
  await page.addInitScript(() => { // Playwright doesn't see the body of a Request
    const [real, sent] = [window.fetch, [] as string[]];
    Object.assign(window, { sent, fetch: async (input: RequestInfo, init?: RequestInit) => {
      if (input instanceof Request && input.url.endsWith('/api/coding/consoles/11/text')) sent.push(await input.clone().text());
      return real(input, init);
    } });
  });
  await page.goto('/coding/1/changes');
  await page.getByRole('link', { name: 'Set up a reviewer' }).click();
  await expect(page).toHaveURL(/\/coding\/1\/settings$/);
  await switchOn(page);
  await page.goto('/coding/1/changes');
  await settled(page);
  await expect(page.locator('main .btn-primary')).toHaveText(['Commit']);
  await panel(page).getByRole('button', { name: 'Have it checked' }).press('Enter');
  const stop = panel(page).getByRole('button', { name: 'Stop' });
  await expect(stop).toBeFocused();
  await expect(panel(page)).toContainText(/The reviewer reads the project\s+\d+ s/);
  await stop.press('Enter');
  await expect(panel(page).getByRole('button', { name: 'Have it checked' })).toBeFocused();
  await expect(page.getByRole('heading', { name: /finding/ })).toHaveCount(0);

  await check(page);
  const list = page.getByRole('list', { name: 'Findings' });
  await expect(list.getByRole('listitem')).toHaveText([/Serious.*src\/index\.js:48.*<a href="https:\/\/example\.com">here<\/a>/s, /Medium/, /Small/]);
  await expect(list.getByRole('link')).toHaveCount(0);
  await expect(page.getByText('3 files were left out')).toBeVisible();
  await expect(page.getByText('is no proof')).toBeVisible();
  const [serious, medium, small] = [0, 1, 2].map((i) => list.getByRole('checkbox').nth(i));
  await expect(serious!).toBeChecked();
  await expect(medium!).toBeChecked();
  await expect(small!).not.toBeChecked();
  await medium!.press('Space');
  await page.getByRole('button', { name: 'Send 1 to the agent' }).press('Enter');
  const dialog = page.getByRole('dialog', { name: 'Send to the agent' });
  await expect(dialog).toContainText('A second model says the following about your changes. Check each point before you change something:');
  await expect(dialog).toContainText('Claude Code · shop');
  const text = dialog.getByLabel('Findings');
  await expect(text).toBeFocused();
  await expect(text).toHaveValue(/^- src\/index\.js:48: A negative/);
  await expectAccessible(page);
  await text.fill('- only this');
  await dialog.getByRole('button', { name: 'Send' }).click();
  await expect(page.getByRole('heading', { name: '3 findings' })).toBeFocused();
  expect(await page.evaluate(() => (window as never as { sent: string[] }).sent.map((body) => JSON.parse(body) as unknown))).toEqual([{ text: 'A second model says the following about your changes. Check each point before you change something:\n- only this' }]);
  await page.getByRole('button', { name: 'Open console' }).click();
  await expect(page).toHaveURL(/\/coding\/1\?console=11/);
});

test('findings are copied when no console waits', async ({ page, start }) => {
  await start();
  await page.addInitScript(() => {
    const written: string[] = [];
    Object.assign(window, { written });
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: async (text: string) => void written.push(text) } });
  });
  await switchOn(page);
  await page.goto('/coding');
  await page.getByRole('textbox', { name: /^Answer/ }).fill('go on');
  await page.getByRole('button', { name: 'Send', exact: true }).click();
  await expect(page.getByRole('textbox', { name: /^Answer/ })).toHaveCount(0);
  await check(page);
  await expect(page.getByRole('button', { name: /to the agent/ })).toHaveCount(0);
  await expect(page.getByText('No console of this workspace waits')).toBeVisible();
  await page.getByRole('button', { name: 'Copy', exact: true }).click();
  const [copied] = await page.evaluate(() => (window as never as { written: string[] }).written);
  expect(copied).toMatch(/^A second model says .*\n- src\/index\.js:48: .*\n- src\/a-long/);
});

test('commits that are not pushed are checked too, up to the limit of the day', async ({ page, start }) => {
  await start();
  await switchOn(page, { daily: 1 });
  await page.goto('/coding/1/changes');
  await page.getByLabel('What changed').fill('Coupons');
  await page.getByRole('button', { name: 'Commit' }).click();
  await expect(page.locator('main .btn-primary')).toHaveText(['Have it checked']);
  await panel(page).getByRole('button', { name: 'Have it checked' }).click();
  await expect(page.getByRole('heading', { name: 'No mistakes found' })).toBeVisible({ timeout: 15_000 });
  await panel(page).getByRole('button', { name: 'Have it checked' }).click();
  await expect(page.getByText('has reached its 1 checks for today')).toBeVisible();
  await page.getByRole('button', { name: 'Push' }).click();
  await expect(panel(page)).toHaveCount(0); // nothing is left to check
});

test('a refused key says what to do', async ({ page, start }) => {
  await start();
  await switchOn(page, { key: 'refused' });
  await page.goto('/coding/1/changes');
  await panel(page).getByRole('button', { name: 'Have it checked' }).click();
  await expect(page.getByText('Enter a new one in the workspace settings.')).toBeVisible({ timeout: 15_000 });
  await expect(panel(page).getByRole('button', { name: 'Have it checked' })).toBeVisible();
});

for (const theme of ['light', 'dark'] as const) {
  test(`findings are accessible and fit a phone, ${theme}`, async ({ page, start }) => {
    await start();
    await useTheme(page, theme);
    await switchOn(page);
    await check(page);
    await expectAccessible(page);
    await page.setViewportSize({ width: 360, height: 740 });
    await settled(page);
    expect(await fits(page)).toBe(true);
    await expectAccessible(page);
    await page.getByRole('button', { name: /to the agent/ }).click();
    await expect(page.getByRole('dialog', { name: 'Send to the agent' })).toBeVisible();
    expect(await fits(page)).toBe(true);
    await expectAccessible(page);
  });
}
