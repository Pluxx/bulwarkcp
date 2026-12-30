import type { Page } from '@playwright/test';
import { expect, expectAccessible, settled, test } from './fixtures.ts';

const dialog = (page: Page) => page.getByRole('dialog');
async function identify(page: Page) {
  await dialog(page).getByRole('textbox', { name: /code/i }).fill('123456');
  await page.keyboard.press('Enter');
}
const drawer = (page: Page) => page.getByRole('complementary', { name: 'Jobs' });
const messages = (page: Page) => page.getByRole('region', { name: 'Messages' });

test('a job tells its result without opening the log', async ({ page, start }) => {
  await start();
  await page.goto('/sites/1');
  await page.getByRole('button', { name: 'Restart', exact: true }).click();
  await expect(messages(page)).toContainText(/Restart.*…/);
  await expect(messages(page)).toContainText(/Restart.*: done/);
  await expect(drawer(page)).toHaveCount(0);
  await messages(page).getByRole('button', { name: 'Show log' }).click();
  await expect(drawer(page)).toContainText('Finished');
});

test('a failed job stays visible until somebody looks, also after a reload', async ({ page, start }) => {
  await start();
  await page.goto('/databases');
  await page.getByRole('button', { name: 'Create database' }).click();
  await dialog(page).getByLabel('Site', { exact: true }).selectOption({ index: 1 });
  await dialog(page).getByLabel('Name', { exact: true }).fill('failing');
  await dialog(page).getByRole('button', { name: 'Create database' }).click();
  await expect(dialog(page)).toHaveCount(0);
  await page.reload();
  const alert = messages(page).locator('[aria-live=assertive]');
  await expect(alert).toContainText('The mock job was asked to fail.');
  await expect(page.getByRole('button', { name: 'Jobs, 1 failed' })).toBeVisible();
  await page.reload(); // it had failed before this one
  await expect(alert).toContainText('The mock job was asked to fail.');
  await expectAccessible(page);
  await alert.getByRole('button', { name: 'Show log' }).click();
  await expect(drawer(page)).toContainText('The mock job was asked to fail.');
  await expect(page.getByRole('button', { name: 'Jobs', exact: true })).toBeVisible();
});

test('the jobs beside a page add no scrollbar', async ({ page, start }) => {
  await page.setViewportSize({ width: 1440, height: 850 });
  await start();
  await page.goto('/');
  await settled(page);
  await page.getByRole('button', { name: /^Jobs/ }).click();
  await expect(drawer(page).getByRole('listitem').first()).toBeVisible();
  const scrolling = await page.evaluate(() => [document.documentElement, ...document.querySelectorAll('nav, main, aside *')].filter((one) => one.scrollHeight > one.clientHeight + 1 && (one === document.documentElement || /auto|scroll/.test(getComputedStyle(one).overflowY))).map((one) => one.id || one.tagName));
  expect(scrolling).toEqual(['main']);
});

test('the box at the top is short and leads to the whole alert', async ({ page, start }) => {
  await start();
  await page.goto('/');
  await page.getByRole('button', { name: '3 new alerts' }).click();
  const row = page.getByRole('dialog').getByRole('listitem').last();
  const title = await row.getByRole('link').innerText();
  await expect(row.getByRole('paragraph')).toHaveCount(2); // title and time
  await row.getByRole('link').click();
  await expect(page).toHaveURL(/\/monitoring\/alerts#alert-\d+$/);
  const chosen = page.locator(new URL(page.url()).hash);
  await expect(chosen).toContainText(title);
  await expect(chosen).toBeInViewport();
  await expect(chosen.getByRole('paragraph')).toHaveCount(1); // detail with the time; the title is a heading
  await expect(chosen.getByRole('paragraph')).toContainText(/\S+ · .*ago/);
});

test('an alert leads to where it is solved', async ({ page, start }) => {
  await start();
  await page.goto('/monitoring/alerts');
  await expect(page.getByRole('button', { name: 'Try again: blog.example.org' })).toBeVisible();
  await page.getByRole('link', { name: 'BulwarkCP 0.2.0 is available' }).click();
  await expect(page).toHaveURL('/system/updates');
  await page.goto('/monitoring/alerts');
  await page.getByRole('button', { name: 'Try again: blog.example.org' }).click();
  await expect(messages(page)).toContainText('Renew');
  await page.getByRole('link', { name: /Certificate of blog\.example\.org/ }).click();
  await expect(page).toHaveURL('/certificates?site=2');
  await expect(page.getByText('Certificates of blog.example.org.')).toBeVisible();
  await expect(page.getByRole('row')).toHaveCount(2);
});

test('a site without a certificate or backup leads to the filled-in form', async ({ page, start }) => {
  await start();
  await page.goto('/sites/6');
  await page.getByRole('link', { name: 'Get a certificate' }).click();
  await expect(dialog(page).getByLabel('Domains')).toHaveValue(/staging\.shop\.example\.com/);
  await expectAccessible(page);
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL('/certificates');
  await expect(dialog(page)).toHaveCount(0);
});

test('one schedule for every site without one', async ({ page, start }) => {
  await start();
  await page.goto('/backups?site=1');
  await page.getByRole('checkbox', { name: /^Also use it for the \d+ other sites/ }).check();
  await page.getByRole('button', { name: 'Save schedule' }).click();
  await expect(page.getByText(/^Schedule saved for \d+ sites$/)).toBeVisible();
  await expect(page.getByRole('checkbox', { name: /^Also use it/ })).toHaveCount(0);
});

test('a restored copy opens in Files', async ({ page, start }) => {
  await start();
  await page.goto('/backups?site=1');
  await page.getByRole('button', { name: /^Restore/ }).first().click();
  await dialog(page).getByRole('button', { name: 'Unpack into the folder' }).click();
  await identify(page);
  await drawer(page).getByRole('link', { name: 'Open the restored copy in Files' }).click();
  await expect(page).toHaveURL(/\/sites\/1\/files\?path=\.restore-4f2a91c0$/);
});

test('restart of the server: only an owner, with its name, and it can be cancelled', async ({ page, start }) => {
  await start({ role: 'admin' });
  await page.goto('/system');
  await expect(page.getByText('An owner can do it on this page.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Restart server…' })).toHaveCount(0);
  await start();
  await page.goto('/system');
  await page.getByRole('button', { name: 'Restart server…' }).click();
  await dialog(page).getByLabel('When').selectOption('At 03:00');
  await dialog(page).getByRole('button', { name: 'Restart server' }).click();
  await expect(dialog(page)).toContainText('This is not the name of this server.');
  await expectAccessible(page);
  await dialog(page).getByLabel('Type “web1” to confirm').fill('web1');
  await dialog(page).getByRole('button', { name: 'Restart server' }).click();
  await identify(page);
  await expect(page.getByRole('main').getByText(/^The server restarts/)).toBeVisible();
  await page.getByRole('button', { name: 'Cancel the restart' }).click();
  await expect(page.getByRole('button', { name: 'Restart server…' })).toBeVisible();
});

test('the search knows other words, sub-pages and parts of a site', async ({ page, start }) => {
  await start();
  await page.goto('/');
  await settled(page);
  const search = async (text: string) => {
    await page.keyboard.press('Control+k');
    await page.getByRole('combobox').fill(text);
  };
  const option = page.getByRole('option');
  await search('ssl');
  await expect(option.first()).toContainText('Certificates');
  await expectAccessible(page);
  await page.keyboard.press('Escape');
  await search('invite');
  await page.keyboard.press('Enter');
  await expect(dialog(page).getByLabel('Email')).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL('/users');
  await search('blog logs');
  await expect(option).toHaveText(/blog\.example\.org: Logs/);
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL('/sites/2/logs');
});

test('first steps on a new panel', async ({ page, start }) => {
  await start({ empty: '1' });
  await page.goto('/');
  const button = page.getByRole('button', { name: 'First steps' });
  await button.click();
  const steps = page.getByRole('dialog', { name: 'First steps' });
  await expect(steps.getByRole('link')).toHaveText(['Create your first site', 'Add a place for backups', 'Add a notification channel']);
  await expectAccessible(page);
  await page.keyboard.press('Escape');
  await expect(button).toHaveCount(0);
  await expect(page.locator('#main')).toBeFocused();
  await page.reload();
  await expect(page.getByText('None yet')).toBeVisible();
  await expect(button).toHaveCount(0);
});

test('the first steps lead on, and a panel with sites has none', async ({ page, start }) => {
  await start({ empty: '1' });
  await page.goto('/');
  await page.getByRole('button', { name: 'First steps' }).click();
  await page.getByRole('link', { name: 'Add a place for backups' }).click();
  await expect(page).toHaveURL('/backups/targets');
  await expect(page.getByRole('button', { name: 'First steps' })).toHaveCount(0);
  await page.evaluate(() => localStorage.removeItem('bcp.first-steps'));
  await start();
  await page.goto('/');
  await expect(page.getByRole('link', { name: /^Sites 1 failed|^Sites/ }).first()).toBeVisible();
  await settled(page);
  await expect(page.getByRole('button', { name: 'First steps' })).toHaveCount(0);
  await expect(page.getByRole('region', { name: 'Open alerts' })).toHaveCount(0);
});

test('folded settings show what is set and open for an error', async ({ page, start }) => {
  await start();
  await page.goto('/sites/1/settings?tab=runtime');
  const limits = page.locator('details').filter({ hasText: 'Limits' });
  await expect(limits).toContainText('At most 512 MiB memory, 100 % processor, 128 processes');
  await limits.locator('summary').click();
  await limits.getByLabel('Processes').fill('1');
  await limits.locator('summary').click();
  await expect(limits.getByLabel('Processes')).toHaveCount(0);
  await page.getByRole('button', { name: 'Save', exact: false }).first().click();
  await expect(limits.getByLabel('Processes')).toBeFocused();
});

test('stop all AI, then only the assistant is switched on again', async ({ page, start }) => {
  await start();
  await page.goto('/agents');
  await page.getByRole('button', { name: 'Stop all AI' }).click();
  await expectAccessible(page);
  await dialog(page).getByRole('button', { name: 'Stop all AI' }).click();
  await identify(page).catch(() => undefined);
  await expect(page.getByText('All AI is stopped')).toBeVisible();
  await page.getByRole('button', { name: 'Switch the assistant on' }).click();
  await expect(page.getByRole('button', { name: 'Stop all AI' })).toBeVisible();
});

test('charts show, whichever answer comes first', async ({ page, start }) => {
  await start();
  await page.route('**/api/metrics/catalog', async (route) => {
    await page.waitForResponse(/\/api\/metrics\?/);
    await route.continue();
  });
  await page.goto('/monitoring');
  await expect(page.locator('.metric').first()).toBeVisible();
});

test('live charts start with the history, also when a live value comes first', async ({ page, start }) => {
  await start();
  let answered = false;
  await page.route(/\/api\/metrics\?/, async (route) => {
    await page.waitForTimeout(3500); // the mock server sends a live value every 2 s
    answered = true;
    await route.continue();
  });
  await page.goto('/monitoring?range=live');
  await expect(page.locator('.metric').first()).toBeVisible({ timeout: 10_000 });
  expect(answered).toBe(true);
});

test('a chart stays the same one when a new value comes in', async ({ page, start }) => {
  await start();
  await page.goto('/monitoring?range=live');
  await page.locator('.metric').first().scrollIntoViewIfNeeded(); // a chart is drawn only near the visible part
  const chart = page.locator('.metric canvas').first();
  await expect(chart).toBeVisible({ timeout: 10_000 });
  const first = await chart.elementHandle();
  await page.waitForTimeout(5000); // the mock server sends a live value every 2 s
  expect(await first!.evaluate((canvas) => canvas.isConnected)).toBe(true);
});

test('alerts leave the bell once they are read, and stay open under Monitoring', async ({ page, start }) => {
  await start();
  await page.goto('/sites');
  await page.getByRole('button', { name: '3 new alerts' }).click();
  await page.getByRole('button', { name: /^Mark as read: BulwarkCP/ }).click();
  await expect(page.getByRole('button', { name: '2 new alerts' })).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('link', { name: 'An AI change waits for approval' }).click();
  await expect(page).toHaveURL(/\/monitoring\/alerts#alert-4$/);
  await expect(page.getByRole('main').getByRole('link', { name: 'BulwarkCP 0.2.0 is available' })).toBeVisible();
  await page.getByRole('button', { name: '1 new alert' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Mark all as read' }).click();
  await expect(page.getByText('Nothing new. 3 alerts are still open.')).toBeVisible();
  await page.reload();
  await expect(page.getByRole('button', { name: 'No new alerts' })).toBeVisible();
});

test('the overview counts failed sign-ins since the last visit and leads to them', async ({ page, start }) => {
  await start();
  await page.goto('/');
  await expect(page.getByText('Your last visit:')).toBeVisible();
  await page.getByRole('link', { name: '12 failed sign-ins since then' }).click();
  await expect(page.getByLabel('Person, action, object or IP')).toHaveValue('login');
});

test('the overview asks an owner without a second factor to set one up, and waits after "Not now"', async ({ page, start }) => {
  await start({ care: 'nofactor' });
  await page.goto('/');
  await expect(page.getByRole('link', { name: 'Set up a second factor' })).toHaveAttribute('href', '/account');
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Not now' }).click();
  await expect(page.locator('#main')).toBeFocused();
  await page.reload();
  await settled(page);
  await expect(page.getByRole('link', { name: 'Set up a second factor' })).toHaveCount(0);
});
