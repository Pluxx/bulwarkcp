import { Buffer } from 'node:buffer';
import { expect, test } from './fixtures.ts';

test('app update: says whether there is a backup, and automatic ones need a plan', async ({ page, start }) => {
  await start({ scripts: 'unplanned', confirm: 'off' });
  await page.goto('/docker/1');
  const version = page.getByRole('region', { name: 'Version' });
  await expect(version.getByText('2026.12 to 2026.12.1-java25')).toBeVisible();
  await expect(version.getByRole('switch', { name: 'Update automatically' })).toBeDisabled();
  await expect(version.getByRole('link', { name: 'Make a backup plan' })).toBeVisible();
  await version.getByRole('button', { name: 'Update' }).click();
  const question = page.getByRole('dialog', { name: 'Update minecraft to 2026.12.1-java25?' });
  await expect(question).toContainText('no backup is made first');
  await question.getByRole('button', { name: 'Update' }).click();
  await page.keyboard.press('Escape');
  await expect(version.getByText('newest version')).toBeVisible();
});

test('app update: automatic updates run at the chosen hour', async ({ page, start }) => {
  await start({ confirm: 'off' });
  await page.goto('/docker/1');
  const version = page.getByRole('region', { name: 'Version' });
  await version.getByRole('switch', { name: 'Update automatically' }).click();
  await expect(version.getByRole('switch', { name: 'Update automatically' })).toBeChecked();
  await version.getByLabel('Around').selectOption({ value: '3' });
  await page.reload();
  await expect(version.getByLabel('Around')).toHaveValue('3');
});

test('savegame: refuses other files, asks and starts the job', async ({ page, start }) => {
  await start({ confirm: 'off' });
  await page.goto('/docker/1?tab=files');
  const section = page.getByRole('region', { name: 'Savegame' });
  const input = section.getByLabel('Upload a savegame');
  await input.setInputFiles({ name: 'world.rar', mimeType: 'application/octet-stream', buffer: Buffer.from('x') });
  await expect(section.getByText('Choose a file that ends with .zip.')).toBeVisible();
  await input.setInputFiles({ name: 'world.zip', mimeType: 'application/zip', buffer: Buffer.alloc(5 * 1024 ** 2, 1) });
  const pieces: string[] = [];
  page.on('request', (request) => { if (request.method() === 'PUT') pieces.push(new URL(request.url()).search); });
  await page.getByRole('dialog', { name: 'Replace the world with world.zip?' }).getByRole('button', { name: 'Replace the world' }).click();
  await expect(page.getByRole('heading', { name: 'Load a savegame into stack minecraft' })).toBeVisible();
  expect(pieces).toEqual(['?offset=0', `?offset=${4 * 1024 ** 2}`]);
});

test('savegame: copies the world and downloads it by itself', async ({ page, start }) => {
  await start({ confirm: 'off' });
  await page.goto('/docker/1?tab=files');
  const section = page.getByRole('region', { name: 'Savegame' });
  await section.getByRole('button', { name: 'Download the savegame' }).click();
  const download = page.waitForEvent('download');
  await page.getByRole('dialog', { name: 'Download the savegame' }).getByRole('button', { name: 'Stop and copy' }).click();
  await expect(section.getByText('The savegame is being copied.')).toBeVisible();
  expect((await download).url()).toContain('/api/stacks/1/savegame');
  await expect(section.getByRole('link', { name: 'Save the file' })).toBeVisible();
});

test('settings files: edits one, explains a missing one and keeps a newer version', async ({ page, start }) => {
  await start({ confirm: 'off' });
  await page.goto('/docker/1?tab=files');
  const section = page.getByRole('region', { name: 'Settings files' });
  await section.getByRole('button', { name: /^bukkit\.yml/ }).click();
  await expect(section.getByText('The app has not made this file yet.')).toBeVisible();
  await section.getByRole('button', { name: /^server\.properties/ }).click();
  const editor = section.getByRole('textbox', { name: 'Content of server.properties' });
  await editor.click();
  await page.keyboard.press('Control+End');
  await page.keyboard.type('pvp=false');
  await section.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(page.getByText('The app reads the file at its next start.')).toBeVisible();
  await page.route('**/config-file', (route) => (route.request().method() === 'PUT' ? route.fulfill({ status: 409, contentType: 'application/json', body: JSON.stringify({ code: 'conflict', message: 'The file was changed meanwhile.' }) }) : route.continue()));
  await editor.click();
  await page.keyboard.type('x');
  await section.getByRole('button', { name: 'Save', exact: true }).click();
  await expect(section.getByText('The file was changed on the server')).toBeVisible();
  await expect(section.getByRole('button', { name: 'Save', exact: true })).toBeDisabled();
});
