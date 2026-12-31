import AxeBuilder from '@axe-core/playwright';
import { expect, test as base, type Page } from '@playwright/test';

export type Start = { state?: string; role?: string; features?: string; empty?: string; full?: string; confirm?: string; backups?: string; module?: string; logs?: string; scripts?: string; players?: string; apps?: string; care?: string; drives?: string; board?: string; attacks?: string; vpn?: string };

export const test = base.extend<{ start: (options?: Start) => Promise<void> }>({
  /** Gives the test its own mock server state. Any browser error, including a CSP violation, fails the test. */
  start: async ({ page, context, baseURL }, use, info) => {
    const errors: string[] = [];
    page.on('pageerror', (error) => errors.push(error.message));
    page.on('console', (message) => {
      // Answers such as 401 are part of a test; the browser logs them as well.
      if (message.type() === 'error' && !message.text().startsWith('Failed to load resource')) errors.push(message.text());
    });
    await context.addCookies([{ name: 'mock', value: info.testId.replace(/\W/g, ''), url: baseURL! }]);
    await use(async (options = {}) => {
      await context.request.get(`/api/__mock?${new URLSearchParams(options)}`, { maxRedirects: 0 });
    });
    expect(errors).toEqual([]);
  },
});
export { expect };

export async function useTheme(page: Page, theme: 'light' | 'dark') {
  await page.addInitScript((value) => localStorage.setItem('bcp.theme', value), theme);
}

/** The page has its heading and nothing is still loading. */
export async function settled(page: Page) {
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible();
  await expect(page.locator('.skeleton, [aria-busy="true"]')).toHaveCount(0);
}

export async function expectAccessible(page: Page) {
  // Colours halfway through a transition are no finding, so there are none meanwhile.
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.evaluate(() => document.getAnimations().forEach((one) => one.effect?.getComputedTiming().endTime !== Infinity && one.finish()));
  const { violations } = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa', 'best-practice']).analyze();
  await page.emulateMedia({ reducedMotion: null });
  expect(violations.map(({ id, nodes }) => `${id}: ${nodes.map((node) => node.target.join(' ')).slice(0, 4).join(' | ')}`)).toEqual([]);
}
