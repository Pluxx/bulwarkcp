import { expect, expectAccessible, settled, test, useTheme } from './fixtures.ts';

test('requests by time and domain: range and domain are in the address and fit a phone', async ({ page, start }) => {
  await start();
  await page.goto('/sites/1');
  await page.getByRole('region', { name: 'Traffic, last 24 hours' }).getByRole('link', { name: 'By domain and time' }).click();
  await expect(page).toHaveURL(/\/sites\/1\/traffic$/);
  await settled(page);
  const requests = page.getByRole('group', { name: 'Requests by status' });
  await expect(requests).toContainText('5xx');
  await expect(requests.locator('canvas')).toBeVisible();
  await expect(page.getByText('Per point: 5 minutes')).toBeVisible();
  await requests.getByRole('button', { name: 'as a table' }).click();
  await expect(requests.getByRole('rowheader')).toHaveText(['2xx', '3xx', '4xx', '5xx']);

  await page.getByRole('button', { name: '90 d' }).click();
  await expect(page).toHaveURL(/range=2160/);
  await expect(page.getByText('Per point: 6 hours')).toBeVisible();
  const other = page.getByRole('link', { name: 'Other names' });
  await other.click();
  await expect(page).toHaveURL(/range=2160&domain=$/);
  await expect(page.getByLabel('Domain', { exact: true })).toHaveValue('');
  await expect(other).toHaveAttribute('aria-current', 'true');
  await expect(page.getByRole('region', { name: 'Most requested' }).first()).toContainText('/wp-login.php');
  await settled(page);
  await expectAccessible(page);
  await useTheme(page, 'dark');
  await page.setViewportSize({ width: 390, height: 800 });
  await page.reload();
  await settled(page);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  await expectAccessible(page);
});

test('requests: refreshed once a minute for short ranges only, never in a hidden tab', async ({ page, start }) => {
  await start();
  await page.clock.install();
  let asked = 0;
  page.on('request', (request) => (asked += Number(request.url().includes('/requests'))));
  await page.goto('/sites/1/traffic?range=1');
  await settled(page);
  expect(asked).toBe(1);
  await page.clock.runFor(61_000);
  await expect.poll(() => asked).toBe(2);
  await page.evaluate(() => {
    Object.defineProperty(document, 'visibilityState', { value: 'hidden', configurable: true });
    document.dispatchEvent(new Event('visibilitychange', { bubbles: true }));
  });
  await page.clock.runFor(180_000);
  expect(asked).toBe(2);
  await page.evaluate(() => {
    Object.defineProperty(document, 'visibilityState', { value: 'visible', configurable: true });
    document.dispatchEvent(new Event('visibilitychange', { bubbles: true }));
  });
  await page.getByRole('button', { name: '7 d' }).click();
  await expect(page.getByText('Per point: 1 hour')).toBeVisible();
  const before = asked;
  await page.clock.runFor(180_000);
  expect(asked).toBe(before);
});

test('requests: empty, switched off and not reachable', async ({ page, start }) => {
  await start();
  await page.goto('/sites/2/traffic');
  await expect(page.getByText('No requests in this period')).toBeVisible();
  await page.route('**/requests?*', (route) => route.fulfill({ status: 422, json: { code: 'invalid', message: 'Broken.' } }));
  await page.goto('/sites/1/traffic');
  await expect(page.getByText('Broken.')).toBeVisible();
  await start({ features: 'none' });
  await page.goto('/sites/1/traffic');
  await expect(page.getByRole('button', { name: 'Switch on' })).toBeVisible();
  await expect(page.getByRole('navigation', { name: 'Parts of the site' }).getByRole('link', { name: 'Traffic' })).toHaveCount(0);
});
