import { expect, expectAccessible, settled, test, useTheme } from './fixtures.ts';

test('the overview shows the hardware and what needs an update', async ({ page, start }) => {
  await start();
  await page.goto('/');
  const hardware = page.getByRole('region', { name: 'Hardware' });
  await expect(hardware).toContainText('NVMe');
  await expect(hardware.getByRole('progressbar', { name: 'md0' })).toHaveAttribute('value', String(312 * 1024 ** 3));
  await expect(hardware.getByRole('progressbar', { name: 'sda' })).toBeVisible();
  await expect(hardware).toContainText('2 × NVMe SSD 954 GiB · 1 × Hard disk 7.28 TiB · RAID1');
  await expect(hardware.getByRole('progressbar', { name: 'nvme' })).toHaveCount(0);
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
