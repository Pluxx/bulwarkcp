import { expect, settled, test } from './fixtures.ts';

test('animations follow the system until the account menu says otherwise', async ({ page, start }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await start();
  await page.goto('/');
  await settled(page);
  const root = page.locator('html');
  const time = () => page.locator('#sidebar').evaluate((bar) => Math.max(...getComputedStyle(bar).transitionDuration.split(',').map(parseFloat)));
  await expect(root).toHaveAttribute('data-motion', 'off');
  expect(await time()).toBe(0);

  await page.getByRole('button', { name: 'Account', exact: true }).click();
  await page.getByRole('menuitemcheckbox', { name: 'Animations' }).click();
  await expect(root).toHaveAttribute('data-motion', 'on');
  expect(await time()).toBeGreaterThan(0.2);
  await page.reload();
  await settled(page);
  await expect(root).toHaveAttribute('data-motion', 'on');
});

test('the overview shows load and temperature, also as an average', async ({ page, start }) => {
  await start();
  await page.goto('/');
  const hardware = page.getByRole('region', { name: 'Hardware' });
  await expect(hardware.getByRole('meter', { name: 'Load' })).toBeVisible();
  await expect(hardware).toContainText(/Temperature\s*[\d.]+ °C/);
  await expect(hardware).toContainText(/[\d.]+ °C on average in 30 minutes/);
});

test('a number with rolling digits reads as plain text', async ({ page, start }) => {
  await start();
  await page.goto('/');
  await expect(page.getByRole('link', { name: /^Updates\s*11\s*Restart needed/ })).toBeVisible();
});

test('a folded section closes softly and opens again', async ({ page, start }) => {
  await start();
  await page.goto('/firewall');
  const section = page.locator('details.card').first();
  const summary = section.locator('summary');
  const content = section.locator(':scope > div');
  await expect(section).not.toHaveAttribute('open');
  for (const _ of [1, 2]) {
    await summary.click();
    await expect(content).toBeVisible();
    await summary.press('Enter');
    await expect(section).not.toHaveAttribute('open');
    await expect(content).toHaveCount(0);
  }
  // Quick clicks: the last one counts, also once all animations are over.
  for (const _ of [1, 2, 3]) await summary.click();
  await section.evaluate((node) => Promise.allSettled(node.getAnimations({ subtree: true }).map(({ finished }) => finished)));
  await expect(section).toHaveAttribute('open');
  await expect(content).toBeVisible();
});
