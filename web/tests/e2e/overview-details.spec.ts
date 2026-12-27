import { expect, expectAccessible, settled, test, useTheme } from './fixtures.ts';

test('the overview shows the hardware and what needs an update', async ({ page, start }) => {
  await start();
  await page.goto('/');
  const hardware = page.getByRole('region', { name: 'Hardware' });
  await expect(hardware).toContainText('NVMe');
  await expect(hardware.getByRole('meter', { name: 'md0' })).toHaveAttribute('aria-valuenow', '33');
  await expect(hardware.getByRole('meter', { name: 'sda' })).toBeVisible();
  await expect(hardware).toContainText('2 × NVMe SSD 954 GiB · 1 × Hard disk 7.28 TiB · RAID1');
  await expect(hardware.getByRole('meter', { name: 'nvme' })).toHaveCount(0);
  await expect(hardware).toContainText(/Running for 41 days, since \w+/);
  const versions = page.getByRole('region', { name: 'Versions' });
  await expect(versions).toContainText('4 updates available, one version without support');
  await expect(versions.getByRole('row').nth(1)).toContainText('PHP 8.4');
  await settled(page);
  await expectAccessible(page);
});

test('updates open in a window that shows the installation', async ({ page, start }) => {
  await start();
  await page.goto('/');
  await page.getByRole('region', { name: 'Versions' }).getByRole('button', { name: 'Updates' }).click();
  const dialog = page.getByRole('dialog', { name: 'Updates' });
  await expect(dialog.getByRole('button', { name: 'Install 22.21.1' })).toBeVisible();
  await expectAccessible(page);
  await dialog.getByRole('button', { name: 'Install security updates' }).click();
  await expect(dialog.getByRole('region', { name: /^Log of/ })).toBeVisible();
  await expectAccessible(page);
  await dialog.getByRole('button', { name: 'Back to the updates' }).click();
  await expect(dialog.getByRole('button', { name: 'Install security updates' })).toBeVisible();
  await dialog.getByRole('button', { name: 'Close' }).last().click();
  await expect(dialog).toHaveCount(0);
});

test('a virtual server without a sensor, dark and narrow', async ({ page, start }) => {
  await start();
  await useTheme(page, 'dark');
  await page.route('**/api/system/hardware', async (route) => {
    const answer = await route.fetch();
    const body = await answer.json();
    delete body.temperature;
    delete body.cpu?.temperature;
    await route.fulfill({ response: answer, json: body });
  });
  await page.setViewportSize({ width: 360, height: 800 });
  await page.goto('/');
  await expect(page.getByRole('region', { name: 'Hardware' })).toContainText('N/A');
  await expectAccessible(page);
  expect(await page.locator('main').evaluate((main) => main.scrollWidth - main.clientWidth)).toBe(0);
});

test('an account that may not see the disks gets no empty block', async ({ page, start }) => {
  await start();
  await page.route('**/api/system/hardware', async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...(await response.json()), disks: [], spaces: [] } });
  });
  await page.goto('/');
  const hardware = page.getByRole('region', { name: 'Hardware' });
  await expect(hardware.getByRole('heading', { name: 'Memory' })).toBeVisible();
  await expect(hardware.getByRole('heading', { name: 'Disks' })).toHaveCount(0);
});

test('a disk without known usage still tells its temperature and model', async ({ page, start }) => {
  await start();
  await page.route('**/api/system/hardware', async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...(await response.json()), spaces: [] } });
  });
  await page.goto('/');
  await expect(page.getByRole('region', { name: 'Hardware' }).getByRole('paragraph').filter({ hasText: /^sda/ })).toHaveText(/34\s°C, sda ST8000NM000A\s*Usage unknown/);
});

test('the overview updates itself as often as somebody wants', async ({ page, start }) => {
  await start();
  const asked: string[] = [];
  page.on('request', (request) => { if (request.url().includes('/metrics/live')) asked.push(new URL(request.url()).search); });
  await page.goto('/');
  const menu = page.getByRole('button', { name: /^Update automatically/ });
  await expect(menu).toHaveText('3 s');
  await expect(page.getByText('Last 5 minutes')).toBeVisible();
  await expect.poll(() => asked).toEqual(['?every=3']);

  await menu.click();
  await expectAccessible(page);
  await page.getByRole('menuitemradio', { name: '1 s', exact: true }).click();
  await expect.poll(() => asked.at(-1)).toBe('?every=1');
  const memory = page.getByRole('region', { name: 'Hardware' }).getByRole('meter', { name: 'Memory' });
  const before = await memory.getAttribute('aria-valuetext');
  await expect(memory).not.toHaveAttribute('aria-valuetext', before!, { timeout: 15_000 });

  await menu.click();
  await page.getByRole('menuitemradio', { name: 'Off' }).click();
  await expect(page.getByText('Last hour')).toBeVisible();
  const until = asked.length;
  await page.reload();
  await expect(menu).toHaveText('Off');
  await settled(page);
  expect(asked).toHaveLength(until);
});
