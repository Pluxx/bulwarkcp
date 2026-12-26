import { expect, expectAccessible, settled, test, useTheme } from './fixtures.ts';

test('a benchmark runs as a job, and its result can be compared with older ones', async ({ page, start }) => {
  await start();
  await page.goto('/system/benchmark');
  await settled(page);
  await expect(page.getByRole('row', { name: /London.*9.4 Gbit\/s/ })).toHaveCount(2);
  await expect(page.getByRole('row', { name: /Singapore.*Server busy/ })).toHaveCount(2);
  const old = page.getByRole('combobox', { name: 'Result' });
  await old.selectOption({ index: 1 });
  await expect(page.getByRole('table', { name: 'Speed of the network' })).toHaveCount(0);

  const begin = page.getByRole('button', { name: 'Start', exact: true });
  await page.getByRole('checkbox', { name: 'Disk' }).uncheck();
  await page.getByRole('checkbox', { name: 'Network' }).uncheck();
  await expect(begin).toBeDisabled();
  await page.getByRole('checkbox', { name: 'Processor' }).check();
  await begin.click();
  await expect(page.getByText('The benchmark is running.')).toBeVisible();
  await expect(old.locator('option')).toHaveCount(3);
  await expect(begin).toBeVisible();
});

test('a series measures again and again until it is stopped', async ({ page, start }) => {
  await start();
  await page.goto('/system/benchmark?tab=repeated');
  await settled(page);
  await expectAccessible(page);
  await page.getByRole('combobox', { name: 'Repeat every' }).selectOption({ label: '3 hours' });
  await page.getByRole('button', { name: 'Start', exact: true }).click();
  await expect(page.getByText(/^Measuring until .*interval: 3 hours/)).toBeVisible();
  await page.getByRole('button', { name: 'Stop', exact: true }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Stop', exact: true }).click();
  await expect(page.getByRole('button', { name: 'Start', exact: true })).toBeVisible();
});

for (const theme of ['light', 'dark'] as const) {
  test(`the results of a series show when the server is slow, ${theme}`, async ({ page, start }) => {
    await useTheme(page, theme);
    await start({ care: 'probe' });
    await page.goto('/system/benchmark?tab=repeated');
    await settled(page);
    await expect(page.getByRole('row', { name: /Disk: write access/ })).toContainText('8 PM to 9 PM');
    await expect(page.getByRole('row', { name: /Response time of the network/ })).toContainText('None');
    await expectAccessible(page);
    await page.setViewportSize({ width: 360, height: 800 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
  });
}
