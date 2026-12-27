import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test } from './fixtures.ts';

/** Lets the page see an account with these second factors. */
async function factors(page: Page, totp: boolean, passkeys: number) {
  await page.route('**/api/session', async (route) => {
    const response = await route.fetch();
    const body = await response.json();
    await route.fulfill({ response, json: { ...body, user: { ...body.user, totp, passkeys } } });
  });
}
const confirmation = (page: Page) => page.getByRole('dialog', { name: 'Confirm it’s you' });
async function ask(page: Page) {
  await page.goto('/settings');
  await page.getByLabel('Require a second factor').uncheck();
  await page.getByRole('button', { name: 'Save settings' }).click();
  await page.getByRole('button', { name: 'Stop requiring it' }).click();
  await expect(confirmation(page)).toBeVisible();
}

test('confirmation: only a passkey, when that is the second factor', async ({ page, start, browserName }) => {
  test.skip(browserName === 'webkit', 'its Linux build lacks parseCreationOptionsFromJSON, which Safari has');
  await start();
  await factors(page, false, 1);
  await ask(page);
  await expect(confirmation(page).getByRole('button', { name: 'Use a passkey' })).toBeFocused();
  await expect(confirmation(page).getByRole('textbox')).toHaveCount(0);
  await expect(confirmation(page).getByLabel('Password')).toHaveCount(0);
  await expect(confirmation(page).getByRole('button', { name: 'Confirm', exact: true })).toHaveCount(0);
  await expectAccessible(page);
});

test('confirmation: the password without a second factor', async ({ page, start }) => {
  await start();
  await factors(page, false, 0);
  await ask(page);
  await expect(confirmation(page).getByLabel('Password', { exact: true })).toBeVisible();
  await expect(confirmation(page).getByRole('button', { name: 'Use a passkey' })).toHaveCount(0);
});

for (const keep of [false, true]) {
  test(`a new password ${keep ? 'keeps' : 'deletes'} the API tokens`, async ({ page, start }) => {
    await start();
    await page.goto('/account');
    await settled(page);
    const box = page.getByRole('checkbox', { name: 'Also delete your 2 API tokens' });
    await expect(box).toBeChecked();
    if (keep) await box.uncheck();
    await page.getByLabel('Current password', { exact: true }).fill('a long passphrase');
    await page.getByLabel('New password', { exact: true }).fill('Another-long-passphrase-1');
    await expectAccessible(page);
    await page.getByRole('button', { name: 'Change password' }).click();
    await expect(page.getByText(keep ? 'Password changed' : 'Password changed, 2 API tokens deleted')).toBeVisible();
    await expect(box).toHaveCount(keep ? 1 : 0);
  });
}

const code = (page: Page) => page.getByRole('dialog', { name: 'Confirm it’s you' }).getByLabel('Code from your authenticator app');
const reauthUntil = async (page: Page) => (await (await page.context().request.get('/api/session')).json()).reauth_until as number;

test('confirming risky actions can be switched off, after a question, and on again', async ({ page, start }) => {
  await start();
  await page.goto('/settings/access');
  await settled(page);
  const risky = page.getByRole('switch', { name: 'Confirm risky actions' });
  await expect(risky).toBeChecked();
  await risky.click();
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Cancel' }).click();
  await expect(risky).toBeChecked();
  await risky.click();
  await page.getByRole('button', { name: 'Stop confirming' }).click();
  const session = page.waitForResponse((response) => response.url().endsWith('/api/session'));
  await code(page).fill('123456');
  await page.keyboard.press('Enter');
  await expect(risky).not.toBeChecked();
  await session; // the page has to know
  await expect(page.getByText('Signing in is enough')).toBeVisible();
  expect(await reauthUntil(page)).toBeGreaterThan(Date.now() / 1000 + 86_400);
  await risky.click();
  await expect(risky).toBeChecked();
  await expect(page.getByRole('dialog')).toHaveCount(0);
});

test('without that confirmation a terminal opens at once, but a new API token still asks', async ({ page, start }) => {
  await start({ confirm: 'off' });
  await page.goto('/sites/1/terminal');
  await page.getByRole('button', { name: 'Open terminal' }).click();
  await expect(page.locator('.xterm-rows')).toContainText('current$');
  await page.getByRole('button', { name: 'Close', exact: true }).click();
  await page.getByRole('button', { name: 'End terminal' }).click();
  await page.goto('/account/tokens');
  expect(await reauthUntil(page)).toBeGreaterThan(Date.now() / 1000 + 86_400);
  await page.getByRole('button', { name: 'Create token' }).first().click();
  await page.getByRole('dialog').getByLabel('Name').fill('Deploy script');
  await page.getByRole('dialog').getByRole('button', { name: 'Create token' }).click();
  await code(page).fill('123456');
  await page.keyboard.press('Enter');
  await expect(page.getByText('bcp_9f2c7a41d0e84b6fa35c1d7be2084f96')).toBeVisible();
});

test('a secret address hides the panel', async ({ page, start }) => {
  await start();
  await page.goto('/settings/access');
  const section = page.getByRole('region', { name: 'Secret address' });
  await expect(section).toContainText('can see the sign-in page');
  await section.getByRole('switch').click();
  await page.getByRole('dialog').getByRole('button', { name: 'Hide the panel' }).click();
  await code(page).fill('123456');
  await page.keyboard.press('Enter');
  const address = section.locator('code');
  await expect(address).toContainText(/^https:\/\/[^/]+\/[a-z0-9]{20}$/);
  await expectAccessible(page);
  const first = await address.textContent();
  await section.getByRole('button', { name: 'New address' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Replace it' }).click();
  await expect(address).not.toHaveText(first!);
  await section.getByRole('switch').click();
  await page.getByRole('dialog').getByRole('button', { name: 'Show it' }).click();
  await expect(address).toHaveCount(0);
});
