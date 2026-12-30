import type { Page } from '@playwright/test';
import { expect, settled, test } from './fixtures.ts';

/** Everything a screenshot could show: texts, tooltips and fields, unless they are covered. */
const readable = (page: Page) => page.evaluate(() => {
  const fields = [...document.querySelectorAll<HTMLInputElement>('input:not([type=hidden], .covered), textarea')].map((field) => field.value);
  const tips = [...document.querySelectorAll('[title], [placeholder], [aria-label]')].flatMap((e) => ['title', 'placeholder', 'aria-label'].map((name) => e.getAttribute(name) ?? ''));
  return [document.title, document.body.innerText, ...fields, ...tips].join('\n').match(/\b(?:owner|dev|viewer|customer|admin|new\.person|ops)@[\w.]+/g) ?? [];
});

const PAGES = ['/', '/jobs', '/account', '/account/sessions', '/account/tokens', '/users', '/audit', '/settings', '/settings?tab=certificates', '/settings/access', '/system/mail', '/audit/history', '/monitoring/alerts', '/monitoring/channels', '/agents', '/agents/access', '/agents/activity', '/sites/1', '/sites/1/settings?tab=history', '/sites/new?kind=wordpress'];
test('no page shows a whole email address', async ({ page, start }) => {
  test.slow(); // 20 pages
  await start();
  for (const path of PAGES) {
    await page.goto(path);
    await settled(page);
    expect(await readable(page), path).toEqual([]);
  }
  await page.goto('/users');
  await page.getByRole('table', { name: 'Users' }).getByRole('button', { name: 'Show the whole address: d***@e***e.com' }).click();
  await expect(page.getByRole('table', { name: 'Users' }).getByText('dev@example.com')).toBeVisible();
});

test('a field shows its address only while it is edited', async ({ page, start }) => {
  await start();
  await page.goto('/settings?tab=certificates');
  const field = page.getByLabel('Contact for certificates');
  await expect(page.getByText('ad***n@e***e.com')).toBeVisible();
  await expect(field).toHaveCSS('color', 'rgba(0, 0, 0, 0)');
  await field.focus();
  await expect(page.getByText('ad***n@e***e.com')).toHaveCount(0);
  await expect(field).not.toHaveCSS('color', 'rgba(0, 0, 0, 0)');
});

test('the account menu shows whole addresses until the page is reloaded', async ({ page, start }) => {
  await start();
  const toggle = async () => {
    await page.getByRole('button', { name: 'Account', exact: true }).click();
    await page.getByRole('menuitemcheckbox', { name: 'Show email addresses' }).click();
    await page.keyboard.press('Escape');
  };
  await page.goto('/audit');
  await settled(page);
  expect(await readable(page)).toEqual([]);
  await toggle();
  await expect.poll(async () => (await readable(page)).length).toBeGreaterThan(0);
  await toggle();
  await expect.poll(() => readable(page)).toEqual([]);

  await toggle();
  await page.getByRole('link', { name: 'Users', exact: true }).first().click();
  await expect(page.getByRole('table', { name: 'Users' }).getByText('dev@example.com')).toBeVisible();
  await expect(page.getByRole('button', { name: /^Show the whole address/ })).toHaveCount(0);
  await page.reload();
  await settled(page);
  expect(await readable(page)).toEqual([]);
});

test('whole addresses are hidden again after the time in the account', async ({ page, start }) => {
  await start();
  await page.clock.install();
  await page.goto('/account');
  await settled(page);
  const minutes = page.getByLabel('Hide them again after');
  await expect(minutes).toHaveValue('5');
  await expect(minutes.getByRole('option')).toHaveCount(10);
  await minutes.selectOption('2');
  await expect(page.getByText('Saved')).toBeVisible();
  await page.getByRole('link', { name: 'Users', exact: true }).first().click();
  await page.getByRole('button', { name: 'Account', exact: true }).click();
  await page.getByRole('menuitemcheckbox', { name: 'Show email addresses' }).click();
  await expect(page.getByRole('table', { name: 'Users' }).getByText('dev@example.com')).toBeVisible();
  await page.clock.fastForward('01:50');
  await expect(page.getByRole('table', { name: 'Users' }).getByText('dev@example.com')).toBeVisible();
  await page.clock.fastForward('00:15');
  await expect(page.getByRole('table', { name: 'Users' }).getByText('dev@example.com')).toHaveCount(0);

  await page.keyboard.press('Escape');
  await page.getByRole('table', { name: 'Users' }).getByRole('button', { name: 'Show the whole address: d***@e***e.com' }).click();
  await expect(page.getByRole('table', { name: 'Users' }).getByText('dev@example.com')).toBeVisible();
  await page.clock.fastForward('02:05');
  await expect(page.getByRole('table', { name: 'Users' }).getByText('dev@example.com')).toHaveCount(0);
});
