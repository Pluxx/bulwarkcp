import { expect, expectAccessible, test } from './fixtures.ts';

test('the overview is arranged with the keyboard and stays that way', async ({ page, start }) => {
  await start();
  await page.goto('/');
  await expect(page.getByRole('heading', { name: 'Recent jobs' })).toBeVisible();
  await page.getByRole('button', { name: 'Arrange the overview' }).click();
  const dialog = page.getByRole('dialog', { name: 'Arrange the overview' });
  await expectAccessible(page);
  await dialog.getByRole('button', { name: 'Move Recent jobs up' }).press('Enter');
  await expect(dialog.getByRole('status')).toHaveText('Recent jobs: place 3 of 5');
  await expect(dialog.getByRole('button', { name: 'Move Recent jobs up' })).toBeFocused();
  await page.keyboard.press('Enter');
  await page.keyboard.press('Enter');
  await expect(dialog.getByRole('button', { name: 'Move Recent jobs down' })).toBeFocused(); // up is switched off now
  await dialog.getByRole('checkbox', { name: 'Hardware' }).uncheck();
  await dialog.getByRole('button', { name: 'Done' }).click();
  await page.reload();
  const headings = page.locator('main').getByRole('heading', { level: 2 });
  await expect(headings.filter({ hasText: /Recent jobs|Server/ })).toHaveText([/Recent jobs/, /Server/]);
  await expect(page.getByRole('heading', { name: 'Hardware' })).toHaveCount(0);
  if (process.env.SHOTS) await page.waitForTimeout(1500), await page.screenshot({ path: '/shots/arranged.png', fullPage: true });
  await page.getByRole('button', { name: 'Arrange the overview' }).click();
  if (process.env.SHOTS) await dialog.screenshot({ path: '/shots/arrange.png' });
  await dialog.getByRole('button', { name: 'Usual order' }).click();
  await expect(dialog.getByRole('checkbox', { name: 'Hardware' })).toBeChecked();
});

test('a new site takes over the settings of another one', async ({ page, start }) => {
  await start();
  const all = await (await page.request.get('/api/sites')).json() as { id: number; domain: string; kind: string }[];
  const like = all.find(({ kind }) => kind === 'php')!;
  const other = await (await page.request.get(`/api/sites/${like.id}`)).json();
  other.config.limits.memory_mb = 1024;
  await page.route(`**/api/sites/${like.id}`, (route) => route.fulfill({ json: other }));
  const { config } = other;
  await page.goto('/sites/new');
  await page.getByLabel('Domain', { exact: true }).fill('brand-new.example');
  await page.getByText('More options').click();
  const memory = page.getByLabel('Memory (MB)');
  const usual = await memory.inputValue();
  await page.getByLabel('Settings like').selectOption(like.domain);
  await expect(memory).toHaveValue(String(config.limits.memory_mb));
  await page.getByLabel('Settings like').selectOption('The usual ones');
  await expect(memory).toHaveValue(usual);
  await page.getByLabel('Settings like').selectOption(like.domain);
  await expect(memory).toHaveValue(String(config.limits.memory_mb));
  await page.getByRole('button', { name: 'Create site' }).click();
  await expect(page).toHaveURL(/\/sites\/\d+$/);
  const { config: made } = await (await page.request.get(`/api${new URL(page.url()).pathname}`)).json();
  expect({ limits: made.limits, php: made.php, version: made.php_version }).toEqual({ limits: config.limits, php: config.php, version: config.php_version });
  expect(made.domains).toEqual(['brand-new.example']);
});

test('WordPress is updated on several sites, and the others are named', async ({ page, start }) => {
  await start();
  await page.goto('/sites');
  await page.getByRole('checkbox', { name: 'Choose all' }).check();
  await page.getByRole('button', { name: 'Update WordPress…' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Update WordPress' }).click();
  await expect(page.getByRole('dialog').getByText('This site has no WordPress that the panel knows of.').first()).toBeVisible();
});
