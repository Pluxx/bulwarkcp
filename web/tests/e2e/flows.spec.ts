import { expect, expectAccessible, settled, test } from './fixtures.ts';

test('first start: setup, authenticator, recovery codes, dashboard', async ({ page, start }) => {
  await start({ state: 'setup' });
  await page.goto('/setup#one-time-token');
  await page.getByLabel('Name').fill('Robin');
  await page.getByLabel('Email').fill('robin@example.com');
  await page.getByLabel('Password', { exact: true }).fill('A-long-passphrase-1');
  await page.keyboard.press('Enter');
  await expect(page, 'the token is gone from the address').toHaveURL('/enroll');
  await page.getByRole('button', { name: 'Set up an app' }).click();
  await expect(page.getByRole('img', { name: /QR/ })).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('textbox', { name: /code/i }).fill('123456');
  await page.keyboard.press('Enter');
  await expect(page.getByText('k0tz-4mq0-x7wd-p0hr')).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('checkbox').check();
  await page.getByRole('button', { name: /continue|done/i }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible();
});

test('sign in with the keyboard only and continue where you wanted to go', async ({ page, start }) => {
  await start({ state: 'anonymous' });
  await page.goto('/jobs');
  await expect(page.getByLabel('Email')).toBeFocused();
  await page.keyboard.type('owner@example.com');
  await page.keyboard.press('Tab');
  await page.keyboard.type('wrong');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('alert')).toContainText('Email or password is wrong.');
  await page.getByLabel('Password', { exact: true }).focus();
  await page.keyboard.press('Control+a');
  await page.keyboard.type('a long passphrase');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('textbox', { name: /code/i })).toBeFocused();
  await page.keyboard.type('123456');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('heading', { level: 1, name: 'Jobs' })).toBeVisible();
});

test('create a site with the keyboard only', async ({ page, start }) => {
  await start();
  await page.goto('/sites/new');
  const tabTo = async (locator: ReturnType<typeof page.getByRole>) => {
    for (let i = 0; i < 40; i++) {
      if (await locator.evaluate((element) => element === document.activeElement)) return;
      await page.keyboard.press('Tab');
    }
    throw new Error('not reachable with Tab');
  };
  await tabTo(page.getByRole('radio', { name: 'Empty PHP site' }));
  await page.keyboard.press('ArrowDown');
  await page.keyboard.press('ArrowDown');
  await expect(page.getByRole('radio', { name: 'Node.js app' })).toBeChecked();
  await page.keyboard.press('Enter');
  await expect(page.getByLabel('Domain'), 'the first error gets the focus').toBeFocused();
  await page.keyboard.type('shop.example.com');
  await expect(page.getByText('Site name: shop2')).toBeVisible();
  await expect(page.getByRole('list', { name: 'DNS records' })).toContainText('shop.example.com203.0.113.10');
  await page.keyboard.press('Enter');
  await expect(page.getByLabel('Start command')).toBeFocused();
  await page.keyboard.type('node server.js');
  await tabTo(page.getByRole('button', { name: 'Create site' }));
  await page.keyboard.press('Enter');
  // The server knows this domain already.
  await expect(page.getByLabel('Domain')).toBeFocused();
  await expect(page.getByText('Another site uses this domain.')).toBeVisible();
  await page.keyboard.press('Control+a');
  await page.keyboard.type('new.example.com');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/\/sites\/\d+$/);
  await expect(page.getByText('In progress: Create new.example.com')).toBeVisible();
  await expect(page.getByRole('region', { name: 'Put your code here' }).getByRole('link')).toHaveText(['Upload files', 'Set up Git deploy', 'Add an SFTP key'], { timeout: 10_000 });
  await expect(page.getByText('In progress')).toHaveCount(0);
  await expect(page.getByText('Not run yet'), 'daily backups are planned').toBeVisible();
  await expectAccessible(page);
});

test('new site: an error inside “More options” opens it, a domain elsewhere blocks nothing', async ({ page, start }) => {
  await start();
  await page.goto('/sites/new?kind=proxy&port=18060');
  await expect(page.getByRole('radio', { name: 'Proxy' })).toBeChecked();
  await expect(page.getByLabel('Port')).toHaveValue('18060');
  await page.getByRole('radio', { name: 'Static files' }).check();
  await page.getByLabel('Domain').fill('away.example.org');
  await page.getByText('More options').click();
  await page.getByLabel('Site name').fill('Shop!');
  await page.getByLabel('Memory (MB)').fill('1');
  await expectAccessible(page);
  await page.getByText('More options').click();
  await expect(page.getByLabel('Site name')).toHaveCount(0);
  await page.getByRole('button', { name: 'Create site' }).click();
  await expect(page.getByLabel('Site name')).toBeFocused();
  await expect(page.getByText('Enter a whole number from 64')).toBeVisible();
  await expectAccessible(page);
  await page.setViewportSize({ width: 360, height: 740 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
  await page.getByLabel('Site name').fill('away');
  await page.getByLabel('Memory (MB)').fill('256');
  await page.getByRole('checkbox', { name: 'Back up daily to Storage box' }).uncheck();
  await page.getByRole('button', { name: 'Create site' }).click();
  await expect(page).toHaveURL(/\/sites\/\d+$/);
  await expect(page.getByText('Not pointing to this server yet: away.example.org.')).toBeVisible();
  await expect(page.getByText('The certificate follows by itself')).toBeVisible({ timeout: 10_000 });
  await expect(page.getByText('No backups', { exact: true })).toBeVisible();
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
  await expectAccessible(page);
});

test('new site: WordPress with databases off is switched on in place and ends with its sign-in', async ({ page, start }) => {
  await start({ features: 'none' });
  await page.goto('/sites/new');
  await page.getByRole('radio', { name: 'WordPress' }).check();
  await expect(page.getByText('About 80 to 150 MB of memory')).toBeVisible();
  await page.getByRole('button', { name: 'Switch on' }).click();
  await page.getByRole('dialog', { name: /identity|you/i }).getByRole('textbox').first().fill('123456');
  await page.keyboard.press('Enter');
  const create = page.getByRole('button', { name: 'Create site' });
  await expect(create).toBeEnabled({ timeout: 10_000 });
  await page.getByLabel('Domain').fill('blog.example.com');
  await expect(page.getByLabel('Admin email')).not.toHaveValue('');
  const password = page.getByLabel('Admin password', { exact: true });
  await expect(password).toHaveValue(/^[\w-]{24}$/);
  await expect(password).toHaveAttribute('type', 'password');
  const secret = await password.inputValue();
  await create.click();
  await expect(page.getByLabel('Site title'), 'an error moves the focus').toBeFocused();
  await page.getByLabel('Site title').fill('Dana’s blog');
  await page.getByLabel('Admin user name').fill('taken');
  await create.click();
  await expect(page.getByLabel('Admin user name'), 'an error of the server lands at its field').toBeFocused();
  await expectAccessible(page);
  await page.getByLabel('Admin user name').fill('dana');
  await create.click();
  await expect(page).toHaveURL(/\/sites\/\d+$/);
  const login = page.getByRole('region', { name: 'Sign in to WordPress' });
  await expect(login).toContainText('dana');
  await expect(login.getByText(secret)).toBeVisible();
  await expect(login.getByRole('link', { name: /blog\.example\.com\/wp-login\.php/ })).toBeVisible({ timeout: 10_000 });
  await expectAccessible(page);
  await page.setViewportSize({ width: 360, height: 740 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
  await login.getByRole('button', { name: 'I have noted this' }).click();
  await expect(page.getByText(secret)).toHaveCount(0);
});

test('new site: an admin who is no owner is told who can switch databases on', async ({ page, start }) => {
  await start({ role: 'admin', features: 'none' });
  await page.goto('/sites/new?kind=drupal');
  await expect(page.getByText('An owner can switch it on under Settings, Features.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Switch on' })).toHaveCount(0);
});

test('WordPress can be installed into a site later', async ({ page, start }) => {
  await start();
  await page.goto('/sites/1');
  await page.getByRole('button', { name: 'More actions' }).click();
  await page.getByRole('menuitem', { name: 'Install WordPress' }).click();
  const dialog = page.getByRole('dialog', { name: 'Install WordPress' });
  await dialog.getByLabel('Site title').fill('Shop');
  await dialog.getByLabel('Admin user name').fill('dana');
  await dialog.getByRole('button', { name: 'Generate password' }).click();
  await expectAccessible(page);
  await dialog.getByRole('button', { name: 'Install WordPress' }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText('Install WordPress on shop').first()).toBeVisible();
  await expect(page.getByRole('region', { name: 'Sign in to WordPress' })).toContainText('dana');
});

test('apps: a missing component is installed in place, each app has its own fields', async ({ page, start }) => {
  await start();
  await page.goto('/sites/new');
  await page.getByRole('radio', { name: 'TYPO3' }).check();
  const create = page.getByRole('button', { name: 'Create site' });
  await expect(create).toBeDisabled();
  await page.getByRole('button', { name: 'Install Composer' }).click();
  await expect(create).toBeEnabled({ timeout: 10_000 });
  await page.keyboard.press('Escape'); // closes the log of the job
  await page.getByLabel('Domain').fill('shop.example.org');
  await page.getByLabel('Site title').fill('Shop');
  await page.getByLabel('Admin user name').fill('Dana');
  await page.getByLabel('Admin password', { exact: true }).fill('correct horse battery');
  await create.click();
  await expect(page.getByText('TYPO3 wants an uppercase')).toBeVisible();
  await expectAccessible(page);
  await page.getByText('More options').click();
  await expect(page.getByLabel('PHP version').getByRole('option')).toHaveText(['PHP 8.5', 'PHP 8.4', 'PHP 8.3']);
  await page.getByLabel('Admin user name').fill('dana');
  await page.getByLabel('Admin password', { exact: true }).fill('Correct horse battery 1');
  await create.click();
  const login = page.getByRole('region', { name: 'Sign in to TYPO3' });
  await expect(login).toContainText('dana');
  await expect(login, 'a password that somebody typed is not shown').not.toContainText('Correct horse');

  await page.goto('/sites/1');
  await page.getByRole('button', { name: 'More actions' }).click();
  await page.getByRole('menuitem', { name: 'Install an app' }).click();
  const dialog = page.getByRole('dialog', { name: 'Install an app' });
  await dialog.getByLabel('App', { exact: true }).selectOption('Symfony');
  await expect(dialog.getByLabel('Site title')).toHaveCount(0);
  await expectAccessible(page);
  await dialog.getByRole('button', { name: 'Install Symfony' }).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText('Install symfony on shop').first()).toBeVisible();
});

test('switching off a feature asks, needs a fresh identity check and updates the navigation', async ({ page, start }) => {
  await start();
  await page.goto('/settings/features');
  await page.getByRole('switch', { name: /Docker/ }).click();
  await page.getByRole('dialog').getByRole('button', { name: 'Switch off' }).click();
  const identity = page.getByRole('dialog', { name: /identity|you/i });
  await expect(identity).toBeVisible();
  await expectAccessible(page);
  await identity.getByRole('textbox').first().fill('123456');
  await page.keyboard.press('Enter');
  await expect(identity).toBeHidden();
  await expect(page.getByRole('switch', { name: /Docker/ })).not.toBeChecked({ timeout: 10_000 });
  await expect(page.getByRole('navigation', { name: 'Sections' }).getByRole('link', { name: 'Docker' })).toHaveCount(0);

  // Switching it on installs it: the log is there at once, and closing it stops nothing.
  await page.getByRole('switch', { name: /Docker/ }).click();
  const log = page.getByRole('dialog', { name: 'Installation' });
  await expect(log).toContainText('Switch on docker');
  await expect(log.getByLabel(/^Log of/).first()).toBeVisible();
  await expectAccessible(page);
  await log.getByRole('button', { name: 'Close', exact: true }).last().click();
  await expect(page.getByRole('switch', { name: /Docker/ })).toBeChecked({ timeout: 10_000 });
  await expect(page.getByRole('navigation', { name: 'Sections' }).getByRole('link', { name: 'Docker' }).locator('use')).toHaveAttribute('href', /#docker$/);
});

test('choose metrics: a new chart appears, charts have a table', async ({ page, start }) => {
  await start();
  await page.goto('/monitoring');
  await settled(page);
  await expect(page.getByRole('heading', { name: 'Core load' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Choose metrics' }).click();
  const dialog = page.getByRole('dialog', { name: 'Choose metrics' });
  await dialog.getByRole('searchbox').fill('core load');
  await dialog.getByRole('checkbox', { name: 'Processor' }).check();
  await expectAccessible(page);
  await dialog.getByRole('button', { name: 'Save selection' }).click();
  await expect(page.getByRole('heading', { name: 'Core load' })).toBeVisible();
  await page.getByRole('button', { name: 'Show Core load as a table' }).click();
  await expect(page.getByRole('region', { name: 'Core load' }).getByRole('row')).toHaveCount(17);
  await page.getByRole('button', { name: 'What Core load means' }).press('Enter');
  await expect(page.getByRole('dialog', { name: 'What Core load means' })).toContainText('Share of time this core was busy. With more than four lines');
  await page.keyboard.press('Escape');
  await page.setViewportSize({ width: 360, height: 740 });
  await page.getByRole('button', { name: 'What Core load means' }).click();
  const box = await page.getByRole('dialog', { name: 'What Core load means' }).boundingBox();
  expect(box!.x + box!.width).toBeLessThanOrEqual(360);
  await expectAccessible(page);
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: 'Live' }).click();
  await expect(page).toHaveURL('/monitoring?range=live');
});

test('palette, job log and theme', async ({ page, start }) => {
  await start();
  await page.goto('/');
  await settled(page);
  await page.keyboard.press('Control+k');
  // The palette is loaded on first use: keys typed before it has the focus go nowhere.
  await expect(page.getByRole('combobox', { name: 'Search and commands' })).toBeFocused();
  await page.keyboard.type('blog');
  await expect(page.getByRole('option', { name: /blog\.example\.org/ }).first()).toBeVisible();
  await expectAccessible(page);
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: /Renew blog\.example\.org/ }).click();
  await expect(page.getByText('warning: 2 files changed while they were read')).toBeVisible();
  await expectAccessible(page);
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: /theme/i }).click();
});

test('the skip link leads to the content', async ({ page, start }) => {
  await start();
  await page.goto('/sites');
  await settled(page);
  await page.keyboard.press('Tab');
  await expect(page.getByRole('link', { name: /skip/i })).toBeFocused();
  await page.keyboard.press('Enter');
  await expect(page.getByRole('main')).toBeFocused();
});
