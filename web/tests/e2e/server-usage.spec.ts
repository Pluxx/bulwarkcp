import { expect, expectAccessible, settled, test, useTheme } from './fixtures.ts';

for (const theme of ['light', 'dark'] as const) {
  test(`overview of a virtual server, ${theme}`, async ({ page, start }) => {
    await useTheme(page, theme);
    await start({ care: 'virtual,traffic' });
    await page.goto('/');
    await settled(page);
    await expect(page.getByText('Signs of a shared or overloaded host')).toBeVisible();
    await expect(page.getByRole('meter', { name: 'Memory', exact: true })).toHaveAttribute('aria-valuetext', '34 %');
    await expect(page.getByRole('meter', { name: 'Traffic this month' })).toHaveAttribute('aria-valuenow', '92');
    await expectAccessible(page);
    await page.setViewportSize({ width: 360, height: 800 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
  });
}

test('a server of its own shows no signs of a host', async ({ page, start }) => {
  await start();
  await page.goto('/');
  await settled(page);
  await expect(page.getByRole('meter', { name: 'Memory', exact: true })).toBeVisible();
  await expect(page.getByText('Signs of a shared or overloaded host')).toHaveCount(0);
  await expect(page.getByText('Traffic this month')).toHaveCount(0);
});

test('traffic is counted by month once somebody switches it on', async ({ page, start }) => {
  await start();
  await page.goto('/monitoring');
  await settled(page);
  await page.getByRole('button', { name: 'Count traffic' }).click();
  const dialog = page.getByRole('dialog');
  await expectAccessible(page);
  await dialog.getByLabel('Included traffic in GB').fill('2000');
  await dialog.getByLabel('First day of the month').fill('31');
  await dialog.getByRole('button', { name: 'Save' }).click();
  await expect(dialog.getByText('Enter a day from 1 to 28.')).toBeVisible();
  await dialog.getByLabel('First day of the month').fill('15');
  await dialog.getByRole('button', { name: 'Save' }).click();
  await expect(dialog).toHaveCount(0);
  await expect(page.getByText('The first numbers come within a minute.')).toBeVisible();
});

test('months of traffic', async ({ page, start }) => {
  await start({ care: 'traffic' });
  await page.goto('/monitoring');
  await settled(page);
  await expect(page.getByText('921 GB of 1 TB used')).toBeVisible();
  await expect(page.getByRole('row', { name: /December 2026/ })).toContainText('90 GB');
  await expectAccessible(page);
});

test('HTTPS of a site can be switched off', async ({ page, start }) => {
  await start();
  await page.goto('/sites/1');
  await settled(page);
  await page.getByRole('button', { name: 'Switch off HTTPS' }).click();
  await expect(page.getByRole('dialog')).toContainText('only reachable over HTTP');
  await page.getByRole('dialog').getByRole('button', { name: 'Switch off HTTPS' }).click();
  await expect(page.getByRole('link', { name: 'Get a certificate' })).toBeVisible({ timeout: 15_000 });
});

test('new sites say when certificates are switched off', async ({ page, start }) => {
  await start({ care: 'nocertificates' });
  await page.goto('/sites/new');
  await settled(page);
  await page.locator('summary', { hasText: 'More options' }).click();
  await expect(page.getByText('New sites get no certificate by themselves')).toBeVisible();
});
