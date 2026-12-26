import { devices } from '@playwright/test';
import { expect, expectAccessible, settled, test } from './fixtures.ts';

const { viewport, hasTouch, userAgent } = devices['iPhone 14'];
test.use({ viewport, hasTouch, userAgent, isMobile: true });
test.skip(({ browserName }) => browserName === 'firefox', 'Firefox has no emulation of phones');

test('controls are large enough for a finger, and fields do not make iOS zoom', async ({ page, start }) => {
  await start();
  for (const path of ['/', '/sites', '/sites/1', '/monitoring', '/users', '/account', '/files/1']) {
    await page.goto(path);
    await settled(page);
    const small = await page.evaluate(() =>
      [...document.querySelectorAll<HTMLElement>('.btn, .input, .select, .tab, .nav-row, .segmented > button, .th-sort')]
        .filter((one) => one.checkVisibility() && (one.getBoundingClientRect().height < 39.5 || one.getBoundingClientRect().width < 39.5))
        .map((one) => `${one.className}: ${one.textContent.trim()}`));
    expect(small, path).toEqual([]);
    const text = await page.evaluate(() => [...document.querySelectorAll('input:not([type=checkbox], [type=radio]), select, textarea')].map((one) => parseFloat(getComputedStyle(one).fontSize)));
    expect(Math.min(16, ...text), path).toBe(16);
    expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth), path).toBe(0);
  }
});

test('a row shows what the screen has no column for', async ({ page, start }) => {
  await start();
  await page.goto('/sites');
  const [first, second] = [page.getByRole('button', { name: /^Details of api/ }), page.getByRole('button', { name: /^Details of blog/ })];
  await first.tap();
  await expect(first).toHaveAttribute('aria-expanded', 'true');
  await expect(page.locator('.details')).toContainText('Certificate');
  await expectAccessible(page);
  await second.tap();
  await expect(page.locator('.details')).toHaveCount(1);
  await second.tap();
  await expect(page.locator('.details')).toHaveCount(0);
  await page.setViewportSize({ width: 1400, height: 900 });
  await expect(first).toHaveCount(0);
});

test('tabs that do not fit are in a menu', async ({ page, start }) => {
  await start();
  await page.goto('/sites/1');
  await page.getByRole('button', { name: /^All parts/ }).tap();
  await expectAccessible(page);
  await page.getByRole('menuitemradio', { name: 'Copies' }).or(page.getByRole('menuitem', { name: 'Copies' })).tap();
  await expect(page).toHaveURL(/\/copies$/);
  await page.goto('/certificates');
  await settled(page);
  await expect(page.getByRole('button', { name: /^All parts/ })).toHaveCount(0);
});

test('a dialog is a sheet at the bottom and opens no keyboard', async ({ page, start }) => {
  await start();
  await page.goto('/users');
  await page.getByRole('button', { name: 'Invite a person' }).tap();
  const dialog = page.getByRole('dialog');
  await expect(dialog.getByRole('heading', { level: 2 })).toBeFocused();
  await expectAccessible(page);
  const box = (await dialog.boundingBox())!;
  expect(Math.round(box.width)).toBe(viewport.width);
  expect(Math.round(box.y + box.height)).toBe(viewport.height);

  // A small one on a large phone, and one that starts with a search field.
  await page.setViewportSize({ width: 430, height: 800 });
  await page.goto('/databases');
  await page.getByRole('button', { name: /^More actions for/ }).first().tap();
  await page.getByRole('menuitem', { name: 'Drop database' }).tap();
  await expect(dialog).toBeVisible();
  expect(Math.round((await dialog.boundingBox())!.width)).toBe(430);
  await page.goto('/monitoring');
  await page.getByRole('button', { name: 'Choose metrics' }).tap();
  await expect(dialog.getByRole('heading', { level: 2 })).toBeFocused();
});

test('the language is in the menu of a phone', async ({ page, start }) => {
  await start();
  await page.goto('/');
  await page.getByRole('button', { name: 'Open navigation' }).or(page.getByRole('button', { name: /menu/i })).first().tap();
  await page.getByRole('button', { name: /language/i }).tap();
  await expect(page.getByRole('menu')).toBeInViewport({ ratio: 1 });
  await expectAccessible(page);
});

test('the terminal has the keys that a phone lacks', async ({ page, start }) => {
  await start();
  await page.goto('/sites/1/terminal');
  await page.getByRole('button', { name: 'Open terminal' }).tap();
  const identity = page.getByRole('dialog', { name: /identity|you/i });
  await identity.getByRole('textbox').first().fill('123456');
  await identity.getByRole('button', { name: /confirm/i }).tap();
  const rows = page.locator('.xterm-rows');
  await expect(rows).toContainText('current$');
  await page.keyboard.type('abc');
  await page.getByRole('button', { name: 'Arrow left' }).tap();
  await expect(rows).toContainText('abc←');
  await expect(page.locator('.xterm-helper-textarea'), 'the keyboard stays open').toBeFocused();
  const ctrl = page.getByRole('button', { name: 'Ctrl', exact: true });
  await ctrl.tap();
  await expect(ctrl).toHaveAttribute('aria-pressed', 'true');
  await expectAccessible(page);
  await page.keyboard.type('c'); // Ctrl+C drops the line
  await expect(ctrl).toHaveAttribute('aria-pressed', 'false');
  await page.keyboard.type('hello\r');
  await expect(rows).toContainText('you typed: hello');
});

test('nothing important is behind the keyboard', async ({ page, start }) => {
  await start();
  // Playwright shows no keyboard, so the visible part of the page gets smaller by hand.
  await page.addInitScript(() => {
    const view = Object.assign(new EventTarget(), { height: innerHeight, offsetTop: 0, scale: 1 });
    Object.defineProperty(window, 'visualViewport', { value: view });
  });
  const keyboard = (height: number) => page.evaluate((px) => {
    Object.assign(visualViewport!, { height: innerHeight - px });
    visualViewport!.dispatchEvent(new Event('resize'));
  }, height);
  const bottom = async (name: string) => {
    const box = (await page.getByRole('button', { name, exact: true }).boundingBox())!;
    return Math.round(box.y + box.height);
  };
  await page.goto('/sites/1/terminal');
  await page.getByRole('button', { name: 'Open terminal' }).tap();
  const identity = page.getByRole('dialog', { name: /identity|you/i });
  await identity.getByRole('textbox').first().fill('123456');
  await keyboard(300);
  await expect.poll(() => bottom('Confirm')).toBeLessThanOrEqual(viewport.height - 300); // once it has slid in
  await identity.getByRole('button', { name: /confirm/i }).tap();
  await expect(page.locator('.xterm-rows')).toContainText('current$');
  await keyboard(0);
  await keyboard(300);
  await expect.poll(() => bottom('Ctrl')).toBeLessThanOrEqual(viewport.height - 300);
  await expect(page.getByRole('button', { name: 'Ctrl', exact: true })).toBeInViewport({ ratio: 1 });
});
