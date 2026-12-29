import { expect, test } from './fixtures.ts';

test('planned restart: days, time and a warning are saved', async ({ page, start }) => {
  await start({ confirm: 'off' });
  await page.goto('/docker/1');
  const section = page.getByRole('region', { name: 'Planned restarts' });
  await section.getByRole('checkbox', { name: 'Restart on schedule' }).check();
  await section.getByRole('checkbox', { name: 'Sunday' }).uncheck();
  await section.getByLabel('At', { exact: true }).fill('04:30');
  await section.getByRole('checkbox', { name: 'Warn the players' }).check();
  await section.getByLabel('Warning text').fill('Restart in {minutes} min');
  await section.getByRole('button', { name: 'Save' }).click();
  await page.reload();
  await expect(section.getByLabel('At', { exact: true })).toHaveValue('04:30');
  await expect(section.getByRole('checkbox', { name: 'Sunday' })).not.toBeChecked();
  await expect(section.getByLabel('Warning text')).toHaveValue('Restart in {minutes} min');
});

test('disk use: measured on demand and cleaned up after a question', async ({ page, start }) => {
  await start({ confirm: 'off' });
  await page.goto('/docker/1');
  const section = page.getByRole('region', { name: 'Disk use' });
  await section.getByRole('button', { name: 'Measure now' }).click();
  await expect(section.getByText('5.04 GiB')).toBeVisible();
  await section.getByRole('button', { name: 'Clean up' }).click();
  const question = page.getByRole('dialog', { name: 'Clean up minecraft?' });
  await expect(question).toContainText('Volumes and your data stay.');
  await question.getByRole('button', { name: 'Clean up' }).click();
  await page.keyboard.press('Escape');
  await expect(section.getByText('4.04 GiB')).toBeVisible();
});
