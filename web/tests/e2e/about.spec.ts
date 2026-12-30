import { expect, expectAccessible, settled, test } from './fixtures.ts';

test('the logo leads home, the version to the searchable changelog', async ({ page, start }) => {
  await start();
  await page.goto('/sites');
  await settled(page);
  const sidebar = page.getByRole('complementary', { name: 'Sections' });
  await sidebar.getByRole('link', { name: /^BulwarkCP Version/ }).click();
  await expect(page).toHaveURL('/about');
  await settled(page);
  await expect(page.getByRole('heading', { name: '0.1.0', exact: false }).last()).toBeVisible();
  await expectAccessible(page);

  const search = page.getByRole('searchbox', { name: 'Search the changelog' });
  await search.fill('hetzner storage');
  await expect(page.getByText(/Hetzner Storage Box/)).toBeVisible();
  await expect(page.getByRole('heading', { name: '0.1.0', exact: false })).toHaveCount(0);
  await expect(page.locator('mark').filter({ hasText: /^Hetzner$/ }).first()).toBeVisible();
  await expectAccessible(page);
  await search.fill('nothing like this');
  await expect(page.getByText('Nothing found')).toBeVisible();

  await sidebar.getByRole('link', { name: 'BulwarkCP, overview' }).click();
  await expect(page).toHaveURL('/');
});

test('automatic DNS: add a domain, look it up and stop', async ({ page, start }) => {
  await start({ confirm: 'off' });
  await page.goto('/certificates/dns-accounts');
  await settled(page);
  const part = page.getByRole('region', { name: 'Automatic DNS' });
  await expect(part.getByText(/old\.example\.com already points to/)).toBeVisible();
  await part.getByRole('button', { name: 'Add domain' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Domain', { exact: false }).first().fill('*.example.com');
  await dialog.getByRole('button', { name: 'Add domain' }).click();
  await expect(dialog.getByText('Enter a domain such as www.example.com.')).toBeVisible();
  await dialog.getByLabel('Domain', { exact: false }).first().fill('www.example.com');
  await expectAccessible(page);
  await dialog.getByRole('button', { name: 'Add domain' }).click();
  await expect(dialog).toHaveCount(0);
  await expect(part.getByRole('row').filter({ hasText: 'www.example.com' })).toContainText('Up to date', { timeout: 15_000 });

  await part.getByRole('switch', { name: 'Look up the public address' }).click();
  await expect(part.getByRole('switch', { name: 'Look up the public address' })).toBeChecked();

  await part.getByRole('button', { name: 'Stop automatic DNS for www.example.com' }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Stop', exact: true }).click();
  await expect(part.getByRole('row').filter({ hasText: 'www.example.com' })).toHaveCount(0);
});

test('an SFTP target asks to compare the key of the server', async ({ page, start }) => {
  await start({ confirm: 'off' });
  await page.goto('/backups/targets');
  await page.getByRole('button', { name: 'Add target' }).click();
  const dialog = page.getByRole('dialog');
  await dialog.getByLabel('Name', { exact: true }).fill('Box');
  await dialog.getByLabel('Where to store backups').selectOption('sftp');
  await dialog.getByLabel('Address').fill('u1@box.example.com:23/backups');
  await dialog.getByRole('button', { name: 'Next' }).click();
  await expect(dialog.getByText(/The server shows the key SHA256:/)).toBeVisible();
  await expectAccessible(page);
  await dialog.getByRole('button', { name: 'It matches, add target' }).click();
  await expect(page.getByText('Key of the panel for the SFTP server')).toBeVisible();
  await expect(page.getByText(/^ssh-ed25519 /)).toBeVisible();
});
