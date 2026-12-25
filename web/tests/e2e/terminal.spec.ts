import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test, useTheme } from './fixtures.ts';

const rows = (page: Page) => page.locator('.xterm-rows');
const parts = (page: Page) => page.getByRole('navigation', { name: 'Parts of the site' });
async function open(page: Page) {
  await page.goto('/sites/1/terminal');
  await page.getByRole('button', { name: 'Open terminal' }).click();
  const identity = page.getByRole('dialog', { name: /identity|you/i });
  await identity.getByRole('textbox').first().fill('123456');
  await identity.getByRole('button', { name: /confirm/i }).click();
  await expect(rows(page)).toContainText('current$');
}
/** Pastes like the browser does after Ctrl+V. */
const paste = (page: Page, text: string) =>
  page.locator('.xterm-helper-textarea').evaluate((area, value) => {
    const data = new DataTransfer();
    data.setData('text/plain', value);
    const event = new ClipboardEvent('paste', { bubbles: true, cancelable: true });
    Object.defineProperty(event, 'clipboardData', { value: data }); // Firefox ignores it in the constructor
    area.dispatchEvent(event);
  }, text);

test('a terminal types, resizes, ends and opens again', async ({ page, start }) => {
  await start();
  await open(page);
  await page.keyboard.type('hello\r');
  await expect(rows(page)).toContainText('you typed: hello');
  await page.setViewportSize({ width: 700, height: 700 });
  await page.keyboard.type('colours\r');
  await expect(rows(page)).toContainText('pale'); // colours without a violation of the security policy
  await expectAccessible(page);
  await page.keyboard.type('exit\r');
  await expect(page.getByRole('status').filter({ hasText: 'Closed' })).toBeVisible();
  await page.getByRole('button', { name: 'Open again' }).click();
  await expect(rows(page)).toContainText('current$');
  await page.getByRole('button', { name: 'Close', exact: true }).click();
  await page.getByRole('button', { name: 'End terminal' }).click();
  await expect(page.getByRole('button', { name: 'Open terminal' })).toBeVisible();
});

test('pasting never runs lines unasked and drops control characters', async ({ page, start }) => {
  await start();
  await open(page);
  await paste(page, 'one\u001b[201~two');
  await expect(rows(page)).toContainText('$ one[201~two');
  await page.keyboard.press('Control+c');
  await page.keyboard.type('raw\r');
  await expect(rows(page)).toContainText('raw');
  await paste(page, 'first\nsecond\n');
  const dialog = page.getByRole('dialog');
  await expect(dialog).toContainText('Paste 2 lines?');
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await expect(rows(page)).not.toContainText('first');
  await paste(page, 'first\nsecond\n');
  await dialog.getByRole('button', { name: 'Paste' }).click();
  await expect(rows(page)).toContainText('you typed: second');
});

test('copy takes the selection, and the keyboard leaves the terminal', async ({ page, start }) => {
  await start();
  await open(page);
  await page.keyboard.type('copyme');
  await expect(rows(page)).toContainText('copyme');
  await page.evaluate(() => {
    const written: string[] = [];
    Object.assign(window, { written });
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: async (text: string) => void written.push(text), readText: async () => 'from the clipboard' } });
  });
  const line = (await rows(page).locator('div').first().boundingBox())!;
  const spot = (await rows(page).getByText('copyme').boundingBox())!;
  await page.mouse.dblclick(spot.x + spot.width - 12, line.y + line.height / 2);
  await page.keyboard.press('Control+c');
  await expect.poll(() => page.evaluate(() => (window as never as { written: string[] }).written)).toEqual(['copyme']);
  await page.getByRole('button', { name: 'Paste' }).click();
  await expect(rows(page)).toContainText('copymefrom the clipboard');
  await page.keyboard.press('Tab');
  await expect(page.locator('.xterm-helper-textarea')).toBeFocused();
  await page.keyboard.press('Control+Shift+X');
  await expect(page.getByRole('button', { name: 'Copy', exact: true })).toBeFocused();
});

test('a click in the command line moves the cursor', async ({ page, start }) => {
  await start();
  await open(page);
  await page.keyboard.type('abcdef');
  const row = rows(page).locator('div').first();
  await expect(row).toContainText('abcdef');
  const [box, size] = [(await row.boundingBox())!, (await row.getByText('abcdef').boundingBox())!];
  const text = (await row.textContent())!.trimEnd();
  const cell = (size.x + size.width - box.x) / text.length;
  await page.mouse.click(box.x + cell * (text.length - 2.5), box.y + box.height / 2);
  await expect(row).toContainText('abcdef←←←'); // the fixture shows the arrow keys it gets
});

test('leaving ends a terminal or keeps it running, also through a reload', async ({ page, start }) => {
  await start();
  const kept = page.getByRole('button', { name: /in the background$/ });
  await open(page);
  await parts(page).getByRole('link', { name: 'Files' }).click();
  const dialog = page.getByRole('dialog', { name: 'Close the terminal?' });
  await dialog.getByRole('button', { name: 'End terminal' }).click();
  await expect(page).toHaveURL(/\/files$/);
  await expect(kept).toHaveCount(0);

  await page.goto('/sites/1/terminal');
  await page.getByRole('button', { name: 'Open terminal' }).click();
  await expect(rows(page)).toContainText('current$');
  await page.keyboard.type('hello\r');
  await expect(rows(page)).toContainText('you typed: hello');
  await parts(page).getByRole('link', { name: 'Files' }).click();
  await expectAccessible(page);
  await dialog.getByRole('button', { name: 'Cancel' }).click();
  await expect(rows(page)).toBeVisible();
  await parts(page).getByRole('link', { name: 'Files' }).click();
  await dialog.getByRole('button', { name: 'Keep running' }).click();
  await expect(page).toHaveURL(/\/files$/);

  await page.goto('/');
  await kept.click();
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Open the terminal of shop' }).click();
  await expect(page).toHaveURL(/\/sites\/1\/terminal$/);
  await expect(rows(page)).toContainText('you typed: hello');
  await expect(kept).toHaveCount(0);
  await page.keyboard.type('again\r');
  await expect(rows(page)).toContainText('you typed: again');

  await page.getByRole('button', { name: 'Close', exact: true }).click();
  await dialog.getByRole('button', { name: 'Keep running' }).click();
  await kept.click();
  await page.getByRole('button', { name: 'End the terminal of shop' }).click();
  await expect(page.getByText('No terminal runs in the background.')).toBeVisible();
});

test('it is there only when the feature is on and the role allows it', async ({ page, start }) => {
  for (const options of [{ features: 'none' }, { role: 'viewer' }]) {
    await start(options);
    await page.goto('/sites/1/terminal');
    await settled(page);
    await expect(parts(page).getByRole('link', { name: 'Terminal' })).toHaveCount(0);
    await expect(page.getByText('You have no access to this')).toBeVisible();
  }
});

test('dark, and for screen readers', async ({ page, start }) => {
  await start();
  await useTheme(page, 'dark');
  await page.addInitScript(() => localStorage.setItem('bcp.terminal-reader', 'on'));
  await open(page);
  await page.keyboard.type('hello\r');
  await expect(page.locator('.xterm-accessibility')).toContainText('you typed: hello');
  await expectAccessible(page);
});
