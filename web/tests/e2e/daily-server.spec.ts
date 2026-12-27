import { expect, expectAccessible, settled, test, useTheme, type Start } from './fixtures.ts';

const PAGES: [string, Start?][] = [['/databases'], ['/system/repair'], ['/system/repair', { empty: '1' }], ['/docker/1'], ['/security'], ['/security', { care: 'nokey' }]];
for (const theme of ['light', 'dark'] as const) {
  for (const [path, state = {}] of PAGES) {
    test(`${path} ${Object.values(state).join()}, ${theme}: accessible and never wider than the screen`, async ({ page, start }) => {
      await start({ ...state, confirm: 'off' });
      await useTheme(page, theme);
      await page.goto(path);
      await settled(page);
      if (path === '/databases') {
        await page.getByRole('button', { name: 'Start recording' }).click();
        await expect(page.getByRole('table', { name: 'Recorded queries' })).toBeVisible();
      }
      await expectAccessible(page);
      await page.setViewportSize({ width: 360, height: 740 });
      await settled(page);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
      await expectAccessible(page);
    });
  }
}

test('slow queries: recorded with a limit of one’s own, by keyboard, and stopped', async ({ page, start }) => {
  await start();
  await page.goto('/databases');
  const part = page.getByRole('region', { name: 'Slow queries' });
  await expect(part.getByText('Nothing has been recorded yet.')).toBeVisible();
  await part.getByLabel('Slower than').selectOption('Other…');
  await part.getByLabel('Milliseconds').fill('5');
  await page.keyboard.press('Enter');
  await expect(part.getByText('Enter a whole number from 10 to 60,000.')).toBeVisible();
  await expect(part.getByLabel('Milliseconds')).toBeFocused();
  await page.keyboard.press('Control+a');
  await page.keyboard.type('800');
  await page.keyboard.press('Enter');
  await expect(part.getByText(/^1[45] min \d\d s left$/)).toBeVisible();
  const table = page.getByRole('table', { name: 'Recorded queries' });
  await expect(table.getByRole('row')).toHaveCount(3); // the third query was faster
  const more = table.getByRole('button', { name: 'Show all' });
  await more.focus();
  await page.keyboard.press('Enter');
  await expect(table.getByRole('button', { name: 'Show less' })).toHaveAttribute('aria-expanded', 'true');
  await part.getByRole('button', { name: 'Stop recording' }).click();
  await expect(part.getByText('Last recording:')).toBeVisible();
  await expect(table).toBeVisible();
  await page.getByRole('tab', { name: 'PostgreSQL' }).click();
  await expect(part.getByText('Nothing has been recorded yet.')).toBeVisible();
  await part.getByRole('button', { name: 'Start recording' }).click();
  const question = page.getByRole('dialog', { name: 'Restart PostgreSQL?' });
  await question.getByRole('button', { name: 'Cancel' }).click();
  await expect(part.getByText('Nothing has been recorded yet.')).toBeVisible();
  await part.getByRole('button', { name: 'Start recording' }).click();
  await question.getByRole('button', { name: 'Restart and record' }).click();
  await expect(part.getByRole('button', { name: 'Stop recording' })).toBeVisible();
});

test('repair: an old list is renewed before anything is put right', async ({ page, start }) => {
  await start({ confirm: 'off' });
  await page.goto('/system/repair');
  await expect(page.getByRole('button', { name: 'Put right' })).toBeVisible();
  await page.clock.setSystemTime(Date.now() + 20 * 60_000);
  await page.getByRole('button', { name: 'Put right' }).click();
  await expect(page.getByText('The list was old, so the panel looked again.')).toBeVisible();
  await expect(page.getByRole('dialog', { name: 'Put right what differs?' })).toHaveCount(0);
});

test('repair: says what it replaces, puts it right and leaves the rest to a person', async ({ page, start }) => {
  await start({ confirm: 'off' });
  await page.goto('/system/repair');
  await expect(page.getByRole('row', { name: /legacy/ })).toContainText('Import a dump into a new database');
  await page.getByRole('button', { name: 'Put right' }).click();
  const question = page.getByRole('dialog', { name: 'Put right what differs?' });
  await expect(question).toContainText('Changes that were made by hand to files of the panel are replaced.');
  await question.getByRole('button', { name: 'Put right' }).click();
  await expect(page.getByText('3 were put right')).toBeVisible();
  await expect(page.getByText('One needs you')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Put right' })).toHaveCount(0);
});

test('images: the update says whether there is a backup, and the newer one is then in use', async ({ page, start }) => {
  await start({ scripts: 'unplanned', confirm: 'off' });
  await page.goto('/docker/1');
  const images = page.getByRole('region', { name: 'Images' });
  await expect(images.getByText('Newer one available')).toBeVisible();
  await expect(images.getByText('Fixed version')).toBeVisible();
  await images.getByRole('button', { name: 'Update images' }).click();
  const question = page.getByRole('dialog', { name: 'Update the images of minecraft?' });
  await expect(question).toContainText('no backup is made first');
  await question.getByRole('button', { name: 'Update images' }).click();
  await page.keyboard.press('Escape');
  await expect(images.getByText('Up to date')).toBeVisible();
  await expect(images.getByRole('button', { name: 'Update images' })).toHaveCount(0);
  await page.goto('/docker/2');
  await expect(images.getByText('Nobody has looked for newer images yet.')).toBeVisible();
  await images.getByRole('button', { name: 'Look for newer ones' }).click();
  await expect(images.getByText('louislam/uptime-kuma:2')).toBeVisible();
});

test('holes in WordPress: the key switches the check on and is never shown again', async ({ page, start }) => {
  await start({ care: 'nokey', confirm: 'off' });
  await page.goto('/security');
  const part = page.getByRole('region', { name: 'Known holes in WordPress' });
  await part.getByRole('button', { name: 'Save and switch on' }).click();
  await expect(part.getByText('Enter the key.')).toBeVisible();
  const key = part.getByLabel('Wordfence key');
  await key.fill('wrong');
  await page.keyboard.press('Enter');
  await expect(part.getByText('Wordfence did not accept this key.')).toBeVisible();
  await key.fill('mock-key');
  await page.keyboard.press('Enter');
  await expect(part.getByText('Wordfence key: set')).toBeVisible();
  await expect(key).toHaveCount(0);
  await expect(part.getByRole('switch', { name: 'Look for known holes in WordPress once a day' })).toBeChecked();
  await part.getByRole('button', { name: 'Check now' }).click();
  await expect(part.getByRole('table', { name: /blog/ }).getByRole('row').nth(1)).toContainText('contact-form-7');
  await expect(part.getByRole('link', { name: 'blog' })).toHaveAttribute('href', '/sites/2');
  await part.getByRole('switch').click();
  await expect(part.getByRole('table')).toHaveCount(0);
  await part.getByRole('button', { name: 'Remove key' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Remove key' }).click();
  await expect(key).toBeVisible();
});

test('holes in WordPress: the page shows the notices of the data', async ({ page, start }) => {
  await start();
  await page.goto('/security');
  await expect(page.getByRole('link', { name: /Copyright 2012-2026 Defiant Inc/ })).toHaveAttribute('rel', /noopener/);
  await page.getByText('License of the data').click();
  await expect(page.getByText('if you keep this notice')).toBeVisible();
});

test('a viewer sees the holes but no key, and no repair', async ({ page, start }) => {
  await start({ role: 'viewer' });
  const refused: string[] = [];
  page.on('response', (response) => response.status() === 403 && refused.push(response.url()));
  await page.goto('/security');
  await settled(page);
  const part = page.getByRole('region', { name: 'Known holes in WordPress' });
  await expect(part.getByText('Wordfence key: set')).toBeVisible();
  await expect(part.getByRole('button', { name: /key|Check now/ })).toHaveCount(0);
  await expect(part.getByRole('switch')).toHaveCount(0);
  await page.goto('/system/repair');
  await settled(page);
  await expect(page.getByRole('link', { name: 'Repair' })).toHaveCount(0);
  expect(refused).toEqual([]);
});
