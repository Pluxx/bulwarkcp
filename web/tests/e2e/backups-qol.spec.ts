import { expect, expectAccessible, settled, test } from './fixtures.ts';

test('backups: a note, keeping one for good, and restoring a single file', async ({ page, start }) => {
  await start();
  await page.goto('/backups?site=1');
  await settled(page);
  const more = () => page.getByRole('button', { name: /^More for the backup from/ }).first();
  await more().click();
  await page.getByRole('menuitem', { name: 'Write a note' }).click();
  await page.getByRole('dialog').getByLabel('Note').fill('Before the update');
  await page.getByRole('button', { name: 'Save note' }).click();
  await expect(page.getByRole('row').nth(1)).toContainText('Before the update');

  await more().click();
  await page.getByRole('menuitem', { name: 'Keep for good' }).click();
  await expect(page.getByText('One backup is kept for good.')).toBeVisible();

  await more().click();
  await page.getByRole('menuitem', { name: 'Restore single files' }).click();
  const browse = page.getByRole('dialog');
  await browse.getByRole('button', { name: 'public', exact: true }).click();
  await expect(browse.getByRole('button', { name: 'Restore index.php' })).toBeVisible();
  await expectAccessible(page);
});
