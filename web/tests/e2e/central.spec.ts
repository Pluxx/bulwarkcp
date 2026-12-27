import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test, useTheme } from './fixtures.ts';

const sections = (page: Page) => page.getByRole('navigation', { name: 'Sections' });
const entry = (page: Page, name: string) => page.locator(`[data-entry="${name}"]`);
/** Chooses with the keyboard alone. */
async function choose(page: Page, text: string) {
  await page.getByRole('button', { name: /^(Site: |Choose a site)/ }).press('Enter');
  await expect(page.getByRole('combobox', { name: 'Find a site' })).toBeFocused();
  await page.keyboard.type(text);
  await page.keyboard.press('Enter');
}

test('files from the main menu: choose a site, browse, edit, and come back to it', async ({ page, start }) => {
  await start();
  const code: string[] = [];
  page.on('response', async (response) => {
    if (response.url().endsWith('.js') && (await response.text().catch(() => '')).includes('cm-editor')) code.push(response.url());
  });
  await page.goto('/');
  await sections(page).getByRole('link', { name: 'Files' }).click();
  await expect(page).toHaveURL(/\/files\/1$/);
  await entry(page, 'public').click();
  await expect(page).toHaveURL(/\/files\/1\?path=public$/);
  await expect(entry(page, 'index.php')).toBeVisible();
  expect(code, 'the editor is loaded with the first file').toEqual([]);
  await entry(page, 'index.php').click();
  await expect(page).toHaveURL(/\/files\/1\?edit=public%2Findex.php$/);
  await expect(page.locator('.cm-content')).toContainText('strict_types');

  await page.getByRole('button', { name: /^Site: / }).click();
  await expectAccessible(page);
  await page.keyboard.press('Escape');
  await choose(page, 'blog');
  await expect(page).toHaveURL(/\/files\/2$/);
  await expect(page.getByRole('button', { name: /^Site: .*blog/ })).toBeFocused();
  await page.goto('/files');
  await expect(page).toHaveURL(/\/files\/2$/);
  await page.goto('/files/99');
  await expect(page.getByText('This site does not exist')).toBeVisible();

  await useTheme(page, 'dark');
  await page.setViewportSize({ width: 390, height: 800 });
  await page.goto('/files/1');
  await settled(page);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  await expectAccessible(page);
  await start({ role: 'viewer' });
  await page.goto('/files');
  await expect(page.getByText('You have no access to this page')).toBeVisible();
  await expect(sections(page).getByRole('link', { name: 'Files' })).toHaveCount(0);
});

test('folders are read ahead one at a time, and the old list stays until the next one is there', async ({ page, start }) => {
  await start();
  const asked: string[] = [];
  const stopped: string[] = [];
  const folderOf = (url: string) => new URL(url).searchParams.get('path')!;
  await page.route('**/files?path=*', async (route) => {
    const folder = folderOf(route.request().url());
    asked.push(folder);
    if (folder !== '.') await new Promise((done) => setTimeout(done, 800));
    await route.continue().catch(() => undefined); // left meanwhile
  });
  page.on('requestfailed', (request) => stopped.push(folderOf(request.url())));
  await page.goto('/files/1');
  await settled(page);
  await entry(page, 'config').hover();
  await expect.poll(() => asked).toEqual(['.', 'config']);
  await entry(page, 'src').hover();
  await expect.poll(() => asked).toEqual(['.', 'config', 'src']);
  expect(stopped).toEqual(['config']);
  await page.waitForTimeout(1000); // the answer has to be there before the click
  await entry(page, 'src').click();
  await expect(entry(page, 'Kernel.php')).toBeVisible({ timeout: 500 });

  await page.getByRole('link', { name: 'Site files' }).click();
  await expect(entry(page, 'public')).toBeVisible();
  await entry(page, 'public').focus();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('navigation', { name: 'Folder' })).toContainText('public');
  await expect(entry(page, 'composer.json')).toBeVisible();
  await expect(page.locator('.skeleton')).toHaveCount(0);
  await expect(entry(page, 'images')).toBeFocused();
  expect(stopped).toEqual(['config']);
});

test('images open in a quick view, a broken one says so', async ({ page, start }) => {
  await start();
  await page.goto('/files/1?path=public/images');
  await entry(page, 'photo-0001.jpg').click();
  const view = page.getByRole('dialog', { name: 'photo-0001.jpg' });
  await expect(view).toContainText('48 × 32 pixels');
  await expectAccessible(page);
  await page.keyboard.press('Escape');
  await expect(entry(page, 'photo-0001.jpg')).toBeFocused();
  await entry(page, 'photo-0002.jpg').click();
  await expect(page.getByRole('dialog')).toContainText('This image cannot be shown');
});

test('terminal from the main menu: nothing opens by itself, and another site asks first', async ({ page, start }) => {
  await start();
  const opened: string[] = [];
  page.on('request', (request) => request.method() === 'POST' && /\/terminal$/.test(request.url()) && opened.push(request.url()));
  await page.goto('/');
  await expect(sections(page).getByRole('link', { name: /Terminal|Security/ })).toHaveText(['Terminal', 'Security']);
  await sections(page).getByRole('link', { name: 'Terminal' }).click();
  await expect(page).toHaveURL(/\/terminal\/1$/);
  await expect(page.getByText('You always work as the user of one site, never as root.')).toBeVisible();
  await page.setViewportSize({ width: 390, height: 800 });
  await expectAccessible(page);
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(390);
  await page.setViewportSize({ width: 1280, height: 800 });
  expect(opened).toEqual([]);
  await page.getByRole('button', { name: 'Open terminal' }).click();
  const dialog = page.getByRole('dialog').last();
  await dialog.getByLabel('Code from your authenticator app').fill('123456');
  await dialog.getByRole('button', { name: 'Confirm' }).click();
  await expect(page.locator('.xterm-rows')).toContainText('current$');

  await choose(page, 'blog');
  await page.getByRole('button', { name: 'Cancel' }).click();
  await expect(page.getByRole('dialog')).toHaveCount(0); // it gives the focus back when it is gone
  await expect(page).toHaveURL(/\/terminal\/1$/);
  await choose(page, 'blog');
  await page.getByRole('button', { name: 'Keep running' }).click();
  await expect(page).toHaveURL(/\/terminal\/2$/);
  await page.getByRole('button', { name: /in the background$/ }).click();
  await page.getByRole('button', { name: 'Open the terminal of shop' }).click();
  await expect(page).toHaveURL(/\/terminal\/1$/);
  await expect(page.locator('.xterm-rows')).toContainText('current$');
  expect(opened).toHaveLength(2); // the first one asked for the identity
  await sections(page).getByRole('link', { name: 'Files' }).click();
  await page.getByRole('button', { name: 'End terminal' }).click();
  await expect(page).toHaveURL(/\/files\/1$/);
});

test('terminal switched off: only who can switch it on sees the entry', async ({ page, start }) => {
  for (const [role, sees] of [['owner', true], ['admin', false], ['developer', false]] as const) {
    await start({ role, features: 'none' });
    await page.goto('/terminal');
    await settled(page);
    await expect(sections(page).getByRole('link', { name: 'Terminal' })).toHaveCount(sees ? 1 : 0);
    await expect(sees ? page.getByRole('button', { name: 'Switch on' }) : page.getByText('You have no access to this page')).toBeVisible();
  }
});
