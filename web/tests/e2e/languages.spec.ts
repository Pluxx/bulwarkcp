import { expect, expectAccessible, settled, test } from './fixtures.ts';
import { LANGUAGES } from '../../src/lib/i18n/languages.ts';

const PAGES = ['/', '/sites', '/sites/new', '/sites/1', '/sites/1/settings', '/databases', '/backups', '/firewall', '/security', '/monitoring', '/system', '/system/components', '/system/repair', '/docker/1', '/sites/1/deploy', '/sites/1/packages', '/sites/1/logs?tab=errors', '/agents/access', '/settings'];
for (const language of Object.keys(LANGUAGES).filter((code) => code !== 'en')) {
  test(`${language}: fits on a small screen`, async ({ page, start }) => {
    test.slow();
    await start();
    await page.addInitScript((code) => localStorage.setItem('bcp.language', code), language);
    await page.setViewportSize({ width: 360, height: 740 });
    for (const path of PAGES) {
      await page.goto(path);
      await settled(page);
      await expect(page.locator('html')).toHaveAttribute('lang', language);
      expect(await page.evaluate(() => document.documentElement.scrollWidth), path).toBeLessThanOrEqual(360);
      expect(await page.evaluate(() => [...document.querySelectorAll('main .card, main button, main select')].filter((e) => !e.closest('.overflow-x-auto, .log') && e.getBoundingClientRect().right > 360).map((e) => e.outerHTML.slice(0, 80))), path).toEqual([]);
    }
    await expectAccessible(page);
  });
}

test('the language is chosen before signing in and stays', async ({ page, start }) => {
  await start({ state: 'anonymous' });
  await page.goto('/login');
  await page.getByRole('button', { name: 'Language: English' }).click();
  await page.getByRole('menuitemradio', { name: 'Deutsch' }).click();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Anmelden');
  await expectAccessible(page);
  await page.reload();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Anmelden');
});

test.describe('without a choice', () => {
  test.use({ locale: 'fr-CA' });
  test('the panel is English, whatever the browser prefers', async ({ page, start }) => {
    await start();
    await page.goto('/settings');
    await expect(page.locator('html')).toHaveAttribute('lang', 'en');
  });
});

test('an owner chooses the languages people can pick', async ({ page, start }) => {
  await start();
  await page.goto('/settings?tab=languages');
  for (const language of ['Italiano', '日本語']) await page.getByLabel(language).uncheck();
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Save settings' }).click();
  await page.getByRole('dialog').getByLabel('Code from your authenticator app').fill('123456');
  await page.keyboard.press('Enter');
  await expect(page.getByText('Settings saved')).toBeVisible();
  await page.getByRole('button', { name: 'Language: English' }).click();
  await expect(page.getByRole('menuitemradio', { name: 'Deutsch' })).toBeVisible();
  await expect(page.getByRole('menuitemradio', { name: 'Italiano' })).toHaveCount(0);
});

test('a language that was switched off falls back to English', async ({ page, start }) => {
  await start();
  await page.goto('/settings');
  await page.evaluate(() => localStorage.setItem('bcp.language', 'de'));
  await page.route(/\/de\.[^/]+\.json$/, (route) => route.fulfill({ status: 404 }));
  await page.reload();
  await expect(page.getByRole('heading', { level: 1 })).toHaveText('Settings');
  expect(await page.evaluate(() => localStorage.getItem('bcp.language'))).toBeNull();
});
