import { mkdirSync, writeFileSync } from 'node:fs';
import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test } from './fixtures.ts';

const dialog = (page: Page) => page.getByRole('dialog').last();
const open = async (page: Page, path: string) => {
  await page.goto(path);
  await settled(page);
};

test('files: several are chosen by keyboard, go to the trash and come back', async ({ page, start }) => {
  await start();
  await open(page, '/sites/1/files');
  await page.locator('[data-entry="README.md"]').focus();
  await page.keyboard.press(' ');
  await page.getByRole('checkbox', { name: 'Choose composer.json' }).check();
  await expect(page.getByText('2 entries chosen')).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Delete', exact: true }).click();
  await dialog(page).getByRole('button', { name: 'Delete' }).click();
  await expect(page.locator('[data-entry="README.md"]')).toHaveCount(0);

  await page.getByRole('button', { name: 'Trash' }).click();
  await expectAccessible(page);
  await dialog(page).getByRole('button', { name: 'Restore README.md' }).click();
  await dialog(page).getByRole('button', { name: 'Close' }).last().click();
  await expect(page.locator('[data-entry="README.md"]')).toBeVisible();
  await page.setViewportSize({ width: 360, height: 740 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
});

test('files: a folder upload keeps its structure and asks before replacing', async ({ page, start }, info) => {
  const folder = info.outputPath('site');
  mkdirSync(`${folder}/css`, { recursive: true });
  writeFileSync(`${folder}/index.html`, 'x');
  writeFileSync(`${folder}/css/a.css`, 'x');
  await start();
  await open(page, '/sites/1/files');
  await page.locator('input[webkitdirectory]').setInputFiles(folder);
  await expect(page.getByRole('region', { name: 'Uploads' }).getByText('Uploaded')).toHaveCount(2);
  await expect(page.locator('[data-entry="site"]')).toBeVisible();

  await page.locator('input[webkitdirectory]').setInputFiles(folder);
  await dialog(page).getByRole('button', { name: 'Replace all' }).click();
  await expect(page.getByRole('region', { name: 'Uploads' }).getByText('Uploaded')).toHaveCount(2);
  await expect(page.getByRole('dialog')).toHaveCount(0);
});

test('files: two chosen text files are compared', async ({ page, start }) => {
  await start();
  await open(page, '/sites/1/files');
  await page.getByRole('checkbox', { name: 'Choose README.md' }).check();
  await expect(page.getByRole('button', { name: 'Compare' })).toHaveCount(0);
  await page.getByRole('checkbox', { name: 'Choose composer.json' }).check();
  await page.route('**/files/content?*', (route) => {
    const old = new URL(route.request().url()).searchParams.get('path')!.endsWith('README.md');
    return route.fulfill({ json: { text: old ? 'same\nold line\n' : 'same\r\nnew line\r\n', etag: 'a', binary: false } });
  });
  await page.getByRole('button', { name: 'Compare' }).click();
  const lines = dialog(page).getByRole('region', { name: 'Differences' });
  await expect(lines).toContainText('old line');
  await expect(lines).toContainText('new line');
  await expectAccessible(page);
  const [before] = (await dialog(page).getByText(/^From /).innerText()).split(' to ');
  await dialog(page).getByRole('button', { name: 'Swap' }).click();
  await expect(dialog(page).getByText(/^From /)).not.toContainText(before!);
  if (process.env.SHOTS) await dialog(page).screenshot({ path: '/shots/compare.png' });
});
