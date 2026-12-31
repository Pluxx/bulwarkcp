import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test, useTheme } from './fixtures.ts';

const PAGE = '/security/attacks';
const tab = (page: Page) => page.getByRole('navigation', { name: 'Security' }).getByRole('link', { name: 'Attack map' });
const map = (page: Page) => page.getByRole('img', { name: /^World map/ });
const noSideways = async (page: Page) => expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
/** Does the upper canvas change by itself? */
const moves = (page: Page) =>
  map(page).evaluate(async (host) => {
    const sky = host.querySelectorAll('canvas')[1]!;
    const before = sky.toDataURL();
    await new Promise((done) => setTimeout(done, 700));
    return sky.toDataURL() !== before;
  });

test('is off at first, says what it does and costs, and can be switched on', async ({ page, start }) => {
  await start({ features: 'ssh', attacks: 'loading' });
  const asked: string[] = [];
  page.on('request', (request) => request.url().includes('/api/security/attacks') && asked.push(request.url()));
  await page.goto('/security');
  await tab(page).click();
  await expect(page.getByRole('heading', { name: 'Attack map is switched off' })).toBeVisible();
  await expect(page.getByText('no address is sent anywhere')).toBeVisible();
  await expect(page.getByText('Nothing keeps running.')).toBeVisible();
  expect(asked).toEqual([]);
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Switch on' }).click();
  await page.getByRole('dialog').getByLabel('Code from your authenticator app').fill('123456');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('heading', { name: 'The list of countries is not ready yet' })).toBeVisible({ timeout: 10_000 });
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(map(page)).toBeVisible();
});

test('only an owner can switch it on, and only admins know of it', async ({ page, start }) => {
  await start({ role: 'admin', features: 'none' });
  await page.goto(PAGE);
  await expect(page.getByText('An owner can switch it on')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Switch on' })).toHaveCount(0);
  await start({ role: 'viewer' });
  await page.goto(PAGE);
  await expect(page.getByText('You have no access')).toBeVisible();
  await expect(tab(page)).toHaveCount(0);
});

test('periods, countries with flags from this server, and addresses', async ({ page, start }) => {
  const flags: string[] = [];
  page.on('response', (response) => response.url().endsWith('.svg') && response.url().includes('/flags-') && flags.push(`${new URL(response.url()).host} ${response.status()}`));
  await start();
  await page.goto(PAGE);
  await expect(page.getByRole('heading', { name: '6,352 attempts from 11 countries' })).toBeVisible();
  const countries = page.getByRole('table', { name: 'Countries' });
  await expect(countries.getByRole('row').nth(1)).toContainText(/China.*SSH: 1,702.*Holes: 138.*1,840/);
  await expect(countries.getByRole('row')).toHaveCount(11);
  await page.getByRole('button', { name: 'Show 2 more countries' }).click();
  await expect(countries.getByRole('row')).toHaveCount(13);
  await expect(countries).toContainText('Unknown country');
  await expect(page.getByRole('table', { name: 'Most active addresses' }).getByRole('img', { name: 'Russia' })).toBeVisible();
  await page.getByRole('button', { name: '1 hour' }).click();
  await expect(page).toHaveURL(/hours=1$/);
  await expect(page.getByRole('heading', { name: /^3\d\d attempts from 11 countries/ })).toBeVisible();
  expect(new Set(flags)).toEqual(new Set(['localhost:4174 200']));
});

test('the place of the server is set with the keyboard or a click', async ({ page, start }) => {
  await start();
  await page.goto(PAGE);
  const button = page.getByRole('button', { name: 'Place of the server' });
  await button.focus();
  await page.keyboard.press('Enter');
  await expect(page.getByLabel('Latitude')).toHaveValue('51');
  await page.getByLabel('Latitude').fill('99');
  await page.keyboard.press('Enter');
  await expect(page.getByLabel('Latitude')).toHaveAccessibleDescription('Enter a number from -60 to 84.');
  await page.getByLabel('Latitude').fill('1.35');
  await page.getByLabel('Longitude').fill('103.82');
  await page.keyboard.press('Enter');
  await expect(page.getByLabel('Latitude')).toHaveCount(0);
  await expect(button).toBeFocused();
  await page.reload();
  await button.click();
  await expect(page.getByLabel('Latitude')).toHaveValue('1.35');
  const box = (await map(page).boundingBox())!;
  await map(page).click({ position: { x: box.width / 2, y: box.height / 2 } });
  await expect(page.getByLabel('Latitude')).toHaveValue(/^1[12](\.\d+)?$/);
  await expect(page.getByLabel('Longitude')).toHaveValue(/^-?0(\.\d+)?$/);
});

test('the curves move, pause, and stand still for people who want less motion', async ({ page, start }) => {
  await start();
  await page.goto(PAGE);
  await expect(map(page)).toBeVisible();
  await expect.poll(() => moves(page)).toBe(true);
  await page.getByRole('button', { name: 'Pause' }).click();
  expect(await moves(page)).toBe(false);
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.reload();
  await expect(page.getByRole('button', { name: 'Play' })).toBeVisible();
  expect(await moves(page)).toBe(false);
  await page.getByRole('button', { name: 'Play' }).click();
  await expect.poll(() => moves(page)).toBe(true);
});

for (const theme of ['light', 'dark'] as const) {
  test(`${theme}: accessible with everything open, unknown or empty, also on a phone`, async ({ page, start }) => {
    await useTheme(page, theme);
    await start({ attacks: 'partial' });
    await page.goto(PAGE);
    await settled(page);
    await expect(page.getByText('could not find out where this server stands')).toBeVisible();
    await expect(page.getByText('The real numbers are higher.')).toBeVisible();
    await expect(page.getByRole('link', { name: 'Open the firewall' })).toHaveAttribute('href', '/firewall?tab=bans');
    await expect(page.getByRole('listitem').filter({ hasText: 'Search for holes' })).toHaveCount(0);
    await expectAccessible(page);
    await page.setViewportSize({ width: 360, height: 740 });
    await noSideways(page);
    await expectAccessible(page);
    await start({ attacks: 'empty' });
    await page.goto(PAGE);
    await expect(page.getByRole('heading', { name: 'Nobody tried to get in' })).toBeVisible();
    await expectAccessible(page);
    await start();
    await page.goto(PAGE);
    await settled(page);
    await noSideways(page);
    await expectAccessible(page);
  });
}
