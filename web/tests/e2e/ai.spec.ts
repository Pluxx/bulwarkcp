import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test } from './fixtures.ts';

const dialog = (page: Page) => page.getByRole('dialog').last();
async function identify(page: Page) {
  await page.getByRole('dialog').getByLabel('Code from your authenticator app').fill('123456');
  await page.keyboard.press('Enter');
}
const SLOW = { timeout: 15_000 };

test('the module is installed, and removed with its keys', async ({ page, start }) => {
  await start({ module: 'missing' });
  await page.goto('/agents/settings');
  await expect(page.getByLabel('Provider', { exact: true })).toHaveCount(0);
  await page.getByRole('main').getByRole('link', { name: 'Open Components' }).click();
  await page.getByRole('button', { name: 'Install LLM Module' }).click();
  await identify(page);
  await expect(page.getByRole('dialog', { name: 'Installation' })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByText('Version 1.0.0')).toBeVisible(SLOW);
  await page.goto('/agents/settings');
  await expect(page.getByLabel('Provider', { exact: true })).toHaveValue('');
  await page.goto('/system/components?tab=packages');
  await page.getByRole('button', { name: 'Remove LLM Module' }).click();
  for (const part of ['the API keys of all providers', 'every consent to send data', 'the AI settings']) await expect(dialog(page)).toContainText(part);
  const remove = dialog(page).getByRole('button', { name: 'Remove', exact: true });
  await expect(remove).toBeEnabled();
  await dialog(page).getByLabel('Also delete the conversations').check();
  await expect(remove).toBeDisabled();
  await dialog(page).getByLabel('Type “LLM Module”').fill('LLM Module');
  await expectAccessible(page);
  await remove.click();
  await expect(page.getByText('Not installed')).toBeVisible(SLOW);
});

for (const [module, words, button] of [['update', 'Version 1.1.0 is available', 'Update LLM Module'], ['unfit', 'Doesn’t fit', 'Update LLM Module'], ['broken', 'Doesn’t work', 'Install again: LLM Module']] as const) {
  test(`module in the state ${module}: says so and offers the way out`, async ({ page, start }) => {
    await start({ module });
    await page.goto('/system/components?tab=packages');
    await expect(page.getByText(words, { exact: true })).toBeVisible();
    await expect(page.getByRole('button', { name: button })).toBeVisible();
    await expectAccessible(page);
  });
}

test('another provider or region needs a new consent', async ({ page, start }) => {
  await start();
  await page.goto('/agents/settings');
  await expect(page.getByLabel('I agree that this data is sent to Anthropic (Claude)')).toBeChecked();
  await expect(page.getByText('Claude Opus 5.6: This model requires Anthropic to keep the data for 30 days.')).toBeVisible();
  await page.getByLabel('Provider', { exact: true }).selectOption('openai');
  const agree = page.getByLabel('I agree that this data is sent to OpenAI (GPT)');
  await expect(agree).not.toBeChecked();
  await expect(page.getByText('Give it again for the new choice')).toBeVisible();
  await expect(page.getByText('Works only with the key of a project')).toBeVisible();
  await page.getByRole('button', { name: 'Save settings' }).click();
  await expect(page.getByText('Settings saved')).toHaveCount(0);
  await agree.check();
  await page.getByRole('button', { name: 'Save settings' }).click();
  await identify(page);
  await expect(page.getByText('Settings saved')).toBeVisible();
  await page.getByRole('button', { name: 'Change OpenAI (GPT)' }).click();
  await dialog(page).getByLabel('Region').selectOption('');
  await expect(dialog(page)).toContainText('Saving withdraws the consent');
  await expectAccessible(page);
  await dialog(page).getByRole('button', { name: 'Save provider' }).click();
  await expect(agree).not.toBeChecked();
});

test('a key is entered with the keyboard, never shown again and removed', async ({ page, start }) => {
  await start();
  const outside: string[] = [];
  page.on('request', (request) => new URL(request.url()).hostname !== 'localhost' && outside.push(request.url()));
  await page.goto('/agents/settings');
  await page.getByRole('button', { name: 'Enter key for Mistral' }).focus();
  await page.keyboard.press('Enter');
  const link = dialog(page).getByRole('link', { name: /Create a key at Mistral AI/ });
  await expect(link).toHaveAttribute('href', 'https://console.mistral.ai/api-keys');
  await expect(link).toHaveAttribute('rel', /noreferrer/);
  await dialog(page).getByRole('textbox', { name: 'API key' }).fill('secret-key-of-the-owner-1');
  await page.keyboard.press('Enter');
  await identify(page);
  await expect(page.getByText('Provider saved')).toBeVisible();
  const change = page.getByRole('button', { name: 'Change Mistral' });
  await change.click();
  await expect(dialog(page).getByRole('textbox', { name: 'API key' })).toHaveValue('');
  expect(await page.content()).not.toContain('secret-key-of-the-owner-1');
  expect(await (await page.request.get('/api/ai/settings')).text()).not.toContain('secret-key');
  await page.keyboard.press('Escape');
  await expect(change).toBeFocused();
  await page.getByRole('button', { name: 'Remove Mistral' }).click();
  await dialog(page).getByRole('button', { name: 'Remove provider' }).click();
  await expect(page.getByRole('button', { name: 'Enter key for Mistral' })).toBeVisible();
  expect(outside).toEqual([]);
});

test('before the first question everybody reads each notice in their language', async ({ page, start }) => {
  await start({ role: 'developer' });
  await page.addInitScript(() => localStorage.setItem('bcp.language', 'de'));
  // A region has a name to translate, too.
  await page.route('**/api/ai/settings', async (route) => {
    const response = await route.fetch();
    const settings = await response.json();
    settings.notices.push({ id: 'eu', name: 'Europe only', notice: 'The models run in the EU or EFTA. Costs 10 % more.' });
    await route.fulfill({ response, json: settings });
  });
  await page.goto('/sites');
  await page.getByRole('button', { name: 'Assistent' }).click();
  const panel = page.getByRole('complementary', { name: 'Assistent' });
  await expect(panel).toContainText('Die Daten gehen an Anthropic');
  await expect(panel).toContainText('Claude Opus 5.6: Dieses Modell erfordert, dass Anthropic die Daten 30 Tage lang speichert.');
  await expect(panel).toContainText('Nur Europa: Die Modelle laufen in der EU oder EFTA. Kostet 10 % mehr.');
  for (const english of ['The data goes to', 'This model requires', 'The models run in']) await expect(panel).not.toContainText(english);
});

test('a conversation of another provider can be read, not continued', async ({ page, start }) => {
  await start();
  await page.goto('/sites');
  await page.getByRole('button', { name: 'Assistant' }).click();
  const panel = page.getByRole('complementary', { name: 'Assistant' });
  await panel.getByRole('button', { name: 'I understand, continue' }).click();
  await panel.getByRole('button', { name: 'Conversations' }).click();
  await panel.getByRole('button', { name: /^How much memory does shop need/ }).click();
  await expect(panel.getByText('About 300 MB at its busiest hour')).toBeVisible();
  await expect(panel.getByText('belongs to another AI provider')).toBeVisible();
  await expect(panel.getByLabel('Your question')).toHaveCount(0);
  await expectAccessible(page);
  await panel.getByRole('button', { name: 'Start a new one' }).click();
  await expect(panel.getByLabel('Your question')).toBeFocused();
});

test('without the module old conversations stay readable', async ({ page, start }) => {
  await start({ module: 'broken' });
  await page.goto('/sites');
  await page.getByRole('button', { name: 'Assistant' }).click();
  const panel = page.getByRole('complementary', { name: 'Assistant' });
  await expect(panel.getByRole('link', { name: 'Open Components' })).toBeVisible();
  await panel.getByRole('button', { name: 'Conversations' }).click();
  await panel.getByRole('button', { name: /^Tidy up old backups/ }).click();
  await expect(panel.getByText('seven daily, four weekly')).toBeVisible();
  await expect(panel.getByLabel('Your question')).toHaveCount(0);
});

const STATES: [string, string[], string[]][] = [
  ['found', ['Worth a look', 'Failed sign-ins over SSH', 'Written by the model claude-haiku-5-5'], ['No comparison yet']],
  ['ok', ['Nothing unusual', 'It added no findings.'], ['Compared with the usual value']],
  ['critical', ['Needs attention now', 'A log was too large'], []],
  ['first', ['No comparison yet', 'The AI wasn’t asked about this check.'], ['Earlier checks']],
  ['waiting', ['Waiting for the answer.'], ['Written by the model']],
  ['retry', ['No answer after one try.'], ['Written by the model']],
  ['failed', ['The AI didn’t answer after 3 tries.', 'fixed rules alone'], ['Written by the model']],
  ['none', ['No check yet', 'The first check starts in a moment.'], ['What the AI says']],
];
for (const [logs, shown, hidden] of STATES) {
  test(`log check, ${logs}`, async ({ page, start }) => {
    await start({ logs });
    await page.goto('/monitoring/log-check');
    await settled(page);
    for (const text of shown) await expect(page.getByRole('main').getByText(text).first()).toBeVisible();
    for (const text of hidden) await expect(page.getByRole('main').getByText(text)).toHaveCount(0);
  });
}

test('log check: "Check now" replaces the result', async ({ page, start }) => {
  await start();
  await page.goto('/monitoring/log-check');
  await expect(page.getByRole('heading', { name: 'Worth a look' })).toBeVisible();
  await page.getByRole('button', { name: 'Check now' }).click();
  await expect(page.getByRole('button', { name: 'Checking…' })).toBeVisible();
  await expect(page.getByRole('heading', { name: 'Nothing unusual' })).toBeVisible(SLOW);
  await expect(page.getByText('Checks started by hand don’t ask the AI. The next planned check does.')).toBeVisible();
  await expect(page.getByText('Started by hand. An open alert stays')).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Show all 13' }).click();
  await expect(page.getByRole('table', { name: 'Earlier checks' }).getByRole('row')).toHaveCount(14);
});

test('log check: too many starts are refused with a reason', async ({ page, start }) => {
  await start();
  await page.goto('/monitoring/log-check');
  await expect(page.getByText('Checks started by hand don’t ask the AI.')).toBeVisible();
  await page.route('**/api/log-check', (route) => (route.request().method() === 'POST' ? route.fulfill({ status: 429, contentType: 'application/json', body: '{"code":"too_many","message":"Too many log checks at once. Wait a minute."}' }) : route.continue()));
  await page.getByRole('button', { name: 'Check now' }).click();
  await expect(page.getByText('Too many log checks at once. Wait a minute.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Check now' })).toHaveAttribute('aria-disabled', 'false');
});

test('log check: the AI has a consent of its own', async ({ page, start }) => {
  await start({ logs: 'none' });
  await page.goto('/monitoring/log-check?tab=settings');
  await page.getByLabel('Every six hours').check();
  await page.getByLabel('Let an AI assess the numbers, too').check();
  await expect(page.getByLabel('Provider', { exact: true })).toHaveValue('');
  await page.getByLabel('Provider', { exact: true }).selectOption('openai');
  await expect(page.getByLabel('Model', { exact: true }).locator('option:checked')).toContainText('GPT-6 Luna');
  await expect(page.getByText('gets only numbers')).toBeVisible();
  await page.getByRole('button', { name: 'Save settings' }).click();
  await expect(page.getByText('The AI needs your consent to get the numbers.')).toBeVisible();
  await page.getByLabel('I agree that this data is sent to OpenAI (GPT)').check();
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Save settings' }).click();
  await identify(page);
  await expect(page.getByText('Settings saved')).toBeVisible();
  expect((await (await page.request.get('/api/log-check')).json()).settings).toMatchObject({ every: 'six_hours', ai: true, provider: 'openai', consent: true });
  await page.getByLabel('Let an AI assess the numbers, too').uncheck();
  await page.getByRole('button', { name: 'Save settings' }).click();
  await expect.poll(async () => (await (await page.request.get('/api/log-check')).json()).settings).toMatchObject({ ai: false, consent: false });
});

test('log check: an admin sees the result only, others nothing', async ({ page, start }) => {
  const tab = page.getByRole('main').getByRole('link', { name: 'Log check' });
  await start({ role: 'admin' });
  await page.goto('/monitoring/log-check');
  await expect(page.getByRole('heading', { name: 'Worth a look' })).toBeVisible();
  await expect(page.getByRole('tab', { name: 'Settings' })).toHaveCount(0);
  await start({ features: 'none' });
  await page.goto('/monitoring');
  await settled(page);
  await expect(tab).toHaveCount(0);
  await page.goto('/monitoring/log-check');
  await expect(page.getByRole('heading', { name: 'Worth a look' })).toHaveCount(0);
  for (const role of ['developer', 'viewer', 'customer']) {
    await start({ role });
    const asked: string[] = [];
    page.on('request', (request) => request.url().endsWith('/api/log-check') && asked.push(role));
    await page.goto('/monitoring/log-check');
    await settled(page);
    await expect(tab).toHaveCount(0);
    await expect(page.getByRole('heading', { name: 'Worth a look' })).toHaveCount(0);
    expect(asked).toEqual([]);
  }
});

test('log check: a failure can be tried again', async ({ page, start }) => {
  await start();
  await page.route('**/api/log-check', (route) => route.fulfill({ status: 500, contentType: 'application/json', body: '{"code":"internal","message":"Something went wrong."}' }));
  await page.goto('/monitoring/log-check');
  const again = page.getByRole('main').getByRole('button', { name: 'Try again' });
  await expect(again).toBeVisible(SLOW);
  await page.unroute('**/api/log-check');
  await again.click();
  await expect(page.getByRole('heading', { name: 'Worth a look' })).toBeVisible();
});
