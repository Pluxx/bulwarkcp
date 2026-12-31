import { expect, expectAccessible, settled, test, useTheme, type Start } from './fixtures.ts';

const PAGES: [string, string, Start?][] = [
  ['setup', '/setup#token', { state: 'setup' }],
  ['login', '/login', { state: 'anonymous' }],
  ['second step', '/login', { state: 'second_factor' }],
  ['enroll', '/enroll', { state: 'enroll' }],
  ...['/', '/about', '/sites', '/sites/new', '/jobs', '/account', '/account/sessions', '/account/tokens', '/account/drives', '/monitoring', '/monitoring/alerts', '/settings', '/settings/access', '/settings/features', '/monitoring/uptime', '/monitoring/channels', '/system', '/system/updates', '/system/components', '/system/components?tab=node', '/system/components?tab=packages', '/system/components?tab=modules', '/monitoring/log-check', '/monitoring/log-check?tab=settings', '/system/cron', '/system/processes', '/system/ports', '/system/benchmark', '/security', '/audit', '/users', '/agents', '/agents/access', '/agents/activity', '/agents/settings', '/databases', '/certificates', '/certificates/dns-accounts', '/backups', '/backups?site=2', '/backups/targets', '/firewall', '/firewall?tab=blocks', '/firewall?tab=bans', '/settings?tab=certificates', '/docker', '/docker/new', '/docker/new?app=minecraft-java', '/docker/new?app=uptime-kuma', '/docker/new?app=compose', '/docker/1', '/docker/1?tab=logs', '/docker/1?tab=console', '/docker/1?tab=settings', '/docker/1?tab=files', '/docker/1?tab=backups', '/docker/1?tab=module-minecraft-mods', '/coding', '/coding/settings', '/coding/1', '/coding/1/changes', '/coding/1/settings', '/coding/1?tab=12'].map((path): [string, string] => [path, path]),
  ['first steps', '/', { empty: '1' }],
  ['new site without features', '/sites/new?kind=wordpress', { features: 'none' }],
  ['AI without its module', '/agents/settings', { module: 'missing' }],
  ['first log check', '/monitoring/log-check', { logs: 'first' }],
  ['critical log check', '/monitoring/log-check', { logs: 'critical' }],
  ['log check without the AI', '/monitoring/log-check', { logs: 'failed' }],
  ['a stack without backups', '/docker/1?tab=backups', { scripts: 'unplanned' }],
  ['backups without a target', '/docker/1?tab=backups', { scripts: 'untargeted' }],
  ['no modules', '/system/components?tab=modules', { scripts: 'none' }],
  ['coding switched off', '/coding', { features: 'none' }],
  ['board of tasks', '/coding/1/board', { board: '1' }],
  ['settings with a board', '/coding/1/settings', { board: '1' }],
  ['board switched off', '/coding/1/board'],
  ['studio', '/coding/studio', { board: '1' }],
  ['studio switched off', '/coding/studio', { features: 'none' }],
  ['docker switched off', '/docker', { features: 'none' }],
  ['not found', '/nothing/here'],
];

for (const theme of ['light', 'dark'] as const) {
  for (const [name, path, state] of PAGES) {
    test(`${name}, ${theme}: accessible and never wider than the screen`, async ({ page, start }) => {
      await start(state);
      await useTheme(page, theme);
      await page.goto(path);
      await settled(page);
      await expectAccessible(page);
      await page.setViewportSize({ width: 360, height: 740 });
      await settled(page);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(360);
      // Cut-off content doesn't make the page wider, so look at the parts as well.
      expect(await page.evaluate(() => [...document.querySelectorAll('main .card, main button, main select')].filter((e) => !e.closest('.overflow-x-auto, .log') && e.getBoundingClientRect().right > 360).map((e) => e.outerHTML.slice(0, 80)))).toEqual([]);
      await expectAccessible(page);
    });
  }
}

const SECTIONS = ['docker', 'coding', 'databases', 'certificates', 'backups', 'firewall', 'security', 'system', 'agents', 'users', 'audit', 'settings', 'sites/1', 'sites/trash', 'monitoring/uptime'];
test('every section has a page with its own title', async ({ page, start }) => {
  await start();
  for (const section of SECTIONS) {
    await page.goto(`/${section}`);
    await settled(page);
    await expect(page.getByText('Not found')).toHaveCount(0);
    expect(await page.title()).toMatch(/^.+ · panel\.example\.com$/);
  }
});

test('features that are off disappear and are not asked for', async ({ page, start }) => {
  await start({ features: 'none' });
  const calls: string[] = [];
  page.on('response', (response) => response.status() === 403 && calls.push(response.url()));
  await page.goto('/');
  await settled(page);
  const nav = page.getByRole('navigation', { name: 'Sections' });
  await expect(nav.getByRole('link', { name: 'Sites' })).toBeVisible();
  for (const name of ['Docker', 'Databases', 'AI access']) await expect(nav.getByRole('link', { name })).toHaveCount(0);
  await page.goto('/sites/new');
  await page.getByRole('radio', { name: 'WordPress' }).check();
  await expect(page.getByText('Databases and LDB is switched off.')).toBeVisible();
  await expect(page.getByRole('button', { name: 'Create site' })).toBeDisabled();
  expect(calls).toEqual([]);
});

test('a viewer sees no admin pages or actions', async ({ page, start }) => {
  await start({ role: 'viewer' });
  const refused: string[] = [];
  page.on('response', (response) => response.status() === 403 && refused.push(response.url()));
  for (const path of ['/sites', '/sites/new', '/monitoring', '/monitoring/alerts', '/monitoring/log-check', '/jobs', '/account/tokens', '/']) {
    await page.goto(path);
    await settled(page);
  }
  expect(refused, 'nothing the role may not read is asked for').toEqual([]);
  await expect(page.getByRole('link', { name: 'Create site' })).toHaveCount(0);
  await expect(page.getByRole('navigation', { name: 'Sections' }).getByRole('link', { name: 'Users' })).toHaveCount(0);
  await page.goto('/settings/features');
  await expect(page.getByRole('switch')).toHaveCount(0);
});

test('a page inside a section leads back to it', async ({ page, start }) => {
  await start();
  await page.goto('/sites/1');
  const path = page.getByRole('navigation', { name: 'Breadcrumb' });
  await path.getByRole('link', { name: 'Sites' }).click();
  await expect(page).toHaveURL('/sites');
  await expect(path).toHaveCount(0);
});

test('a job planned for later does not count as running', async ({ page, start }) => {
  await start();
  await page.goto('/jobs');
  await expect(page.getByRole('row', { name: /Remove what copying left/ })).toContainText('Planned');
  await expect(page.getByRole('button', { name: 'Jobs', exact: true })).toBeVisible();
});

test('only the content scrolls, never the document as well', async ({ page, start }) => {
  await start();
  await page.setViewportSize({ width: 1280, height: 600 });
  for (const path of ['/settings/access', '/sites/1/traffic', '/files/1']) {
    await page.goto(path);
    await settled(page);
    expect(await page.evaluate(() => document.documentElement.scrollHeight), path).toBe(600);
  }
});
