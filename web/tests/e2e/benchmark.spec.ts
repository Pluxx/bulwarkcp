import { expect, settled, test } from './fixtures.ts';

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
