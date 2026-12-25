import type { Locator, Page } from '@playwright/test';
import { expect, settled, test } from './fixtures.ts';

/** The whole menu is inside the window, and what is too tall can be scrolled. */
async function expectInside(page: Page, menu: Locator) {
  await expect(menu).toBeVisible();
  await expect.poll(async () => {
    const { x, y, width, height } = (await menu.boundingBox())!;
    const window = page.viewportSize()!;
    return x >= 0 && y >= 0 && x + width <= window.width && y + height <= window.height;
  }).toBe(true);
  expect(await menu.evaluate((element) => element.scrollWidth - element.clientWidth)).toBeLessThanOrEqual(0);
}

test('no menu of the top bar is cut off, whatever its content and the window', async ({ page, start }) => {
  await start();
  await page.route('**/api/session', async (route) => {
    const answer = await route.fetch();
    const body = await answer.json();
    body.user.email = 'a.very.long.address.of.somebody.in.accounting@subsidiary.example.com';
    await route.fulfill({ response: answer, json: body });
  });
  const menu = page.locator('[popover]:popover-open');
  for (const size of [{ width: 1440, height: 900 }, { width: 1024, height: 320 }, { width: 360, height: 640 }]) {
    await page.setViewportSize(size);
    await page.goto('/');
    await settled(page);
    const triggers = page.locator('header [popovertarget]:visible');
    expect(await triggers.count()).toBeGreaterThan(2);
    for (const trigger of await triggers.all()) {
      await trigger.click();
      await expectInside(page, menu);
      await page.keyboard.press('Escape');
    }
  }
  await page.getByRole('button', { name: 'Account' }).click();
  await page.setViewportSize({ width: 320, height: 300 }); // while it is open
  await expectInside(page, menu);
});

test('menus of table rows open upwards at the end of the window', async ({ page, start }) => {
  await start();
  await page.setViewportSize({ width: 1280, height: 500 });
  await page.goto('/databases');
  await settled(page);
  const rows = page.locator('main table [popovertarget]');
  for (const trigger of [rows.first(), rows.last()]) {
    await trigger.click();
    await expectInside(page, page.locator('[popover]:popover-open'));
    await page.keyboard.press('Escape');
  }
});

test('on a narrow screen the open tab is in view, and the search opens again at once', async ({ page, start }) => {
  await page.setViewportSize({ width: 360, height: 640 });
  await start();
  await page.goto('/system/ports');
  await expect(page.getByRole('link', { name: 'Ports' })).toBeInViewport({ ratio: 0.95 });
  const search = page.getByRole('dialog', { name: 'Search and commands' });
  for (let i = 0; i < 3; i++) {
    await page.keyboard.press('Control+k');
    await expect(search).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(search).toHaveCount(0);
  }
});
