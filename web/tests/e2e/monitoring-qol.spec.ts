import { expect, expectAccessible, settled, test } from './fixtures.ts';

test('Alerts can be muted for a while and the page says until when', async ({ page, start }) => {
  await start({ confirm: 'off' });
  await page.goto('/monitoring/alerts');
  await settled(page);
  await page.getByRole('button', { name: 'Mute alerts' }).click();
  await page.getByRole('menuitem', { name: 'For 8 hours' }).click();
  await expect(page.getByText('Alerts are muted until', { exact: false })).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Mute alerts' }).click();
  await page.getByRole('menuitem', { name: 'End the mute' }).click();
  await expect(page.getByText('Alerts are muted until', { exact: false })).toBeHidden();
});

test('A check shows its availability and outages, and domains are looked up only when switched on', async ({ page, start }) => {
  await start();
  await page.goto('/monitoring/uptime');
  await settled(page);
  await page.getByRole('button', { name: /history of https:\/\/shop\.example\.com\/$/ }).click();
  const history = page.getByRole('dialog', { name: 'History of https://shop.example.com/' });
  await expect(history).toContainText('The history is shorter than 30 days.');
  await expect(history).toContainText('error 502');
  await expectAccessible(page);
  await page.keyboard.press('Escape');
  await page.goto('/certificates');
  await settled(page);
  await expect(page.getByText('example.de')).toBeHidden();
  await page.getByRole('switch', { name: 'Warn before expiry' }).click();
  await expect(page.getByText('example.de')).toBeVisible();
});
