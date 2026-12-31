import { readFileSync } from 'node:fs';
import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test, useTheme } from './fixtures.ts';

const KEY = 'mockPrivateKey';
async function confirmIdentity(page: Page) {
  const identity = page.getByRole('dialog', { name: 'Confirm it’s you' });
  await identity.getByRole('textbox').first().fill('123456');
  await page.keyboard.press('Enter');
}
const device = (page: Page, name: string) => page.getByRole('list', { name: 'Devices of the VPN' }).getByRole('listitem').filter({ hasText: name });
const adding = (page: Page) => page.getByRole('main').getByRole('button', { name: 'Add device' });
async function toCode(page: Page, name = 'Work phone') {
  await adding(page).press('Enter');
  const form = page.getByRole('dialog', { name: 'Add a device' });
  await expect(form.getByLabel('Name')).toBeFocused();
  await page.keyboard.type(name);
  await page.keyboard.press('Enter');
  await confirmIdentity(page);
  const dialog = page.getByRole('dialog', { name: `Set up “${name}”` });
  await expect(dialog.getByRole('img', { name: /QR code/ })).toBeVisible();
  return dialog;
}

test('the first device: a code to scan, the word when it connects, and the key is gone', async ({ page, start }) => {
  await start({ vpn: 'none,connects' });
  await page.goto('/security/vpn');
  await expect(page.getByRole('heading', { name: 'On: no device yet' })).toBeVisible();
  const dialog = await toCode(page);
  await expect(dialog.getByText('Waiting for the first connection')).toBeVisible();
  await expect(dialog.getByRole('heading', { name: '“Work phone” is connected' })).toBeVisible({ timeout: 15_000 });
  await expect(dialog.getByRole('img', { name: /QR code/ })).toHaveCount(0);
  await expect(dialog.getByRole('button', { name: 'Done' })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(dialog).toHaveCount(0);
  await expect(adding(page)).toBeFocused();
  await expect(page.getByRole('heading', { name: 'On: one device, 1 connected now' })).toBeVisible();
  await expect(device(page, 'Work phone')).toContainText(/Connected.*All traffic.*2 MiB transferred/s);
});

test('behind a router the page says what devices reach at the public address', async ({ page, start }) => {
  await start({ vpn: 'mapped' });
  await page.goto('/security/vpn');
  await expect(page.getByText('at 9.9.9.10, too (ports 80, 443 and 844). For SSH they use 10.77.0.1.')).toBeVisible();
});

test('the key is only in the file, and closing asks until somebody has it', async ({ page, start }) => {
  await start();
  await page.goto('/security/vpn');
  const dialog = await toCode(page);
  const traces = () => page.evaluate(() => JSON.stringify([location.href, { ...localStorage }, { ...sessionStorage }, document.documentElement.outerHTML]));
  expect(await traces()).not.toContain(KEY);
  await page.keyboard.press('Escape');
  const question = page.getByRole('dialog', { name: 'Close without setting up the device?' });
  await question.getByRole('button', { name: 'Cancel' }).click();
  const download = page.waitForEvent('download');
  await dialog.getByRole('button', { name: 'Download file' }).click();
  const file = await download;
  expect(file.suggestedFilename()).toBe('vpn-panel.conf');
  expect(readFileSync(await file.path(), 'utf8')).toContain(KEY);
  await page.keyboard.press('Escape');
  await expect(page.getByRole('dialog')).toHaveCount(0);
  await expect(device(page, 'Work phone')).toContainText('Never connected');
  expect(await traces()).not.toContain(KEY);

  // The button that says so is enough, too.
  await adding(page).click();
  await page.getByRole('dialog').getByLabel('Name').fill('Second');
  await page.getByRole('dialog').getByRole('button', { name: 'Next' }).click(); // the identity still counts
  await page.getByRole('button', { name: 'It’s on my device' }).click();
  await expect(page.getByRole('dialog')).toHaveCount(0);
});

test('mistakes and failures are said where they happen', async ({ page, start }) => {
  await start({ vpn: 'fails,internet' });
  await page.goto('/security/vpn');
  await adding(page).click();
  const form = page.getByRole('dialog', { name: 'Add a device' });
  await expect(form.getByRole('radio', { name: 'All traffic' })).toBeDisabled();
  await expect(form).toContainText('Not possible while “Internet through the server” is off');
  await form.getByRole('button', { name: 'Next' }).click();
  await expect(form.getByText('Enter a name.')).toBeVisible();
  await form.getByLabel('Name').fill('Old phone');
  await form.getByRole('button', { name: 'Next' }).click();
  await confirmIdentity(page);
  const dialog = page.getByRole('dialog', { name: 'Set up “Old phone”' });
  await expect(dialog.getByRole('alert')).toContainText(/its code doesn’t work.*The network interface could not be changed/s);
  await expect(dialog.getByRole('img', { name: /QR code/ })).toHaveCount(0);
  await dialog.getByRole('button', { name: 'Close' }).last().click();
  await expect(page.getByRole('dialog')).toHaveCount(0);

  await start({ vpn: 'nameless' });
  await page.goto('/security/vpn');
  await expect(page.getByText('doesn’t know at which name or address')).toBeVisible();
  await expect(page.getByLabel('Address that devices connect to')).toBeVisible();
});

test('a device is deleted after a question, but not the one in use', async ({ page, start }) => {
  await start({ vpn: 'here' });
  await page.goto('/security/vpn');
  await expect(device(page, 'Laptop')).toContainText('You are here through this device.');
  await expect(device(page, 'Laptop').getByRole('button')).toHaveCount(0);
  await expect(page.getByRole('switch', { name: 'Devices may open the panel' })).toBeDisabled();
  await page.getByRole('button', { name: 'Delete My phone' }).press('Enter');
  const question = page.getByRole('dialog', { name: 'Delete the device “My phone”?' });
  await expect(question).toContainText('has no internet until the tunnel is switched off');
  await question.getByRole('button', { name: 'Delete device' }).click();
  await confirmIdentity(page);
  await expect(device(page, 'My phone')).toContainText('Deleting…');
  await expect(adding(page)).toBeFocused();
  await expect(device(page, 'My phone')).toHaveCount(0);

  await page.getByText('More', { exact: true }).click();
  await page.getByLabel('Port (UDP)').fill('51821');
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByText('To change the port, open the panel another way.')).toBeVisible();
});

test('switches and settings say what they cost before they change something', async ({ page, start }) => {
  await start();
  await page.goto('/security/vpn');
  const internet = page.getByRole('switch', { name: 'Internet through the server' });
  await internet.press('Space');
  const question = page.getByRole('dialog', { name: 'Switch off the internet through the server?' });
  await expect(question).toContainText('One device sends all its traffic here.');
  await question.getByRole('button', { name: 'Switch off' }).click();
  await confirmIdentity(page);
  await expect(page.getByRole('main').getByText('Changing…')).toBeVisible();
  await expect(internet).not.toBeChecked();
  await expect(internet).toBeEnabled();

  await page.getByText('More', { exact: true }).click();
  await page.getByLabel('Name servers of the devices').fill('quad9');
  await page.getByLabel('Port (UDP)').fill('25565');
  await page.getByRole('button', { name: 'Save' }).click();
  await expect(page.getByText('Enter one or two IPv4 addresses')).toBeVisible();
  await page.getByLabel('Name servers of the devices').fill('9.9.9.9 149.112.112.112');
  await page.getByRole('button', { name: 'Save' }).click();
  const port = page.getByRole('dialog', { name: 'Change the port of the VPN?' });
  await expect(port).toContainText('3 devices lose their connection and need a new file');
  await port.getByRole('button', { name: 'Change' }).click();
  await expect(page.getByText('Port 25565 is used already.')).toBeVisible();
  await page.getByLabel('Port (UDP)').fill('51821');
  await page.getByRole('button', { name: 'Save' }).click();
  await port.getByRole('button', { name: 'Change' }).click();
  await expect(device(page, 'Tablet')).toContainText('UDP port 51821');
  await expect(page.getByLabel('Name servers of the devices')).toHaveValue('9.9.9.9, 149.112.112.112');
});

test('an admin only looks, and what is off is not shown', async ({ page, start }) => {
  await start({ role: 'admin' });
  await page.goto('/security');
  await page.getByRole('link', { name: 'VPN' }).click();
  await expect(page.getByText('Only an owner can add devices')).toBeVisible();
  await expect(page.getByRole('main').getByRole('switch', { disabled: false })).toHaveCount(0);
  await expect(page.getByRole('main').getByRole('button', { name: /Add device|Delete|Save/ })).toHaveCount(0);
  await start({ features: 'docker' });
  await page.goto('/security');
  await settled(page);
  await expect(page.getByRole('link', { name: 'VPN' })).toHaveCount(0);
  await page.goto('/security/vpn');
  await expect(page.getByRole('heading', { name: 'VPN is switched off' })).toBeVisible();
  await start({ role: 'viewer' });
  await page.goto('/security/vpn');
  await expect(page.getByRole('heading', { name: 'You have no access to this page' })).toBeVisible();
});

test('an error can be tried again', async ({ page, start }) => {
  await start();
  await page.route('**/api/vpn', (route) => route.fulfill({ status: 500, json: { code: 'internal', message: 'It broke.' } }));
  await page.goto('/security/vpn');
  await expect(page.getByText('It broke.')).toBeVisible({ timeout: 15_000 });
  await page.unroute('**/api/vpn');
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByRole('heading', { name: 'On: 3 devices, 1 connected now' })).toBeVisible();
});

async function fits(page: Page) {
  expect(await page.evaluate(() => [...document.querySelectorAll('main .card, main button, dialog[open] *')].filter((element) => element.getBoundingClientRect().right > 360).length)).toBe(0);
  await expectAccessible(page);
}

for (const theme of ['light', 'dark'] as const) {
  for (const vpn of ['here', 'none', 'full', 'blocked,odd', 'closed,internet,down']) {
    test(`the state "${vpn}" is accessible and fits a phone, ${theme}`, async ({ page, start }) => {
      await useTheme(page, theme);
      await page.setViewportSize({ width: 360, height: 740 });
      await start({ vpn });
      await page.goto('/security/vpn');
      await settled(page);
      await fits(page);
      if (!vpn.includes('down')) return;
      await page.getByText('More', { exact: true }).click();
      await expect(page.getByLabel('Port (UDP)')).toBeVisible();
      await fits(page);
    });
  }

  test(`adding a device is accessible and fits a phone, ${theme}`, async ({ page, start }) => {
    await useTheme(page, theme);
    await page.setViewportSize({ width: 360, height: 740 });
    await start();
    await page.goto('/security/vpn');
    await adding(page).click();
    await expect(page.getByRole('dialog')).toBeVisible();
    await fits(page);
    await page.keyboard.press('Escape');
    await toCode(page);
    await fits(page);
  });
}
