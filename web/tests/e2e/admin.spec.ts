import { expect, expectAccessible, settled, test } from './fixtures.ts';
import type { Page } from '@playwright/test';

const dialog = (page: Page) => page.getByRole('dialog').last();
/** Confirms the identity, when the server asks for it. */
async function identify(page: Page) {
  await page.getByRole('dialog').getByLabel('Code from your authenticator app').fill('123456');
  await page.keyboard.press('Enter');
}

test('settings: turning off the second factor asks first', async ({ page, start }) => {
  await start();
  await page.goto('/settings?tab=certificates');
  await page.getByLabel('Contact for certificates').fill('nonsense');
  await page.getByRole('button', { name: 'Save settings' }).click();
  await expect(page.getByText('Enter a plain email address')).toBeVisible();
  await page.getByLabel('Contact for certificates').fill('ops@example.com');
  await page.getByRole('tab', { name: 'Security' }).click();
  await page.getByLabel('Require a second factor').uncheck();
  await page.getByRole('button', { name: 'Save settings' }).click();
  await expect(dialog(page)).toContainText('A stolen password alone');
  await dialog(page).getByRole('button', { name: 'Stop requiring it' }).click();
  await identify(page);
  await expect(page.getByText('Settings saved')).toBeVisible();
});

test('access: warns before a lock-out and shows the way back', async ({ page, start }) => {
  await start();
  await page.goto('/settings/access');
  await expect(page.getByRole('button', { name: 'Add my address' })).toHaveCount(0); // the network includes it
  await page.getByLabel('Who may open it').fill('203.0.113.0/24');
  await page.getByRole('button', { name: 'Add my address' }).click();
  await expect(page.getByLabel('Who may open it')).toHaveValue('203.0.113.0/24\n198.51.100.24');
  await page.getByLabel('Host name').fill('panel2.example.com');
  await page.getByLabel('Who may open it').fill('0.0.0.0/0');
  await page.getByRole('button', { name: 'Save access' }).click();
  await expect(dialog(page)).toContainText('Everyone on the internet');
  await expect(dialog(page)).toContainText('Passkeys belong to a name');
  await expect(dialog(page)).toContainText('ssh -L 8443:127.0.0.1:8443');
  await expectAccessible(page);
  await dialog(page).getByRole('button', { name: 'Change access' }).click();
  await identify(page);
  await expect(page.getByText('Access saved')).toBeVisible();
  await expect(page.getByRole('region', { name: 'Messages' }).getByText('Set up panel2.example.com')).toBeVisible();
  await expect(page.getByRole('link', { name: 'https://panel2.example.com' })).toBeVisible();
  await expect(page.getByText('The panel now opens at')).toBeVisible({ timeout: 15_000 });
  await expectAccessible(page);
});

test('server: updates, components, services', async ({ page, start }) => {
  await start();
  await page.goto('/system');
  await expect(page.getByText('An update needs a restart of the server')).toBeVisible();
  await expect(page.getByText(/these stacks still run: minecraft/)).toBeVisible();
  await expect(page.getByRole('link', { name: 'Open Docker' })).toHaveAttribute('href', '/docker');
  await page.getByRole('button', { name: 'Actions for ssh' }).click();
  await expect(page.getByRole('menuitem', { name: 'Stop' })).toHaveCount(0);
  await page.goto('/system/updates');
  await expect(page.getByRole('row').nth(1)).toContainText('Security');
  await page.getByRole('button', { name: 'Install security updates' }).click();
  await expect(page.getByRole('complementary', { name: 'Jobs' })).toBeVisible();
  await page.goto('/system/components');
  await expect(page.getByText('About 200 MB of disk space.').first()).toBeVisible();
  await page.getByRole('tab', { name: 'Databases' }).click();
  await expect(page.getByRole('listitem').filter({ hasText: 'PostgreSQL' })).toBeVisible();
  await page.reload();
  await expect(page.getByRole('tab', { name: 'Databases' })).toHaveAttribute('aria-selected', 'true');
  await expectAccessible(page);
  await page.getByRole('tab', { name: 'PHP', exact: true }).click();
  await expect(page.getByRole('listitem').filter({ hasText: 'PHP 8.4' }).first()).toContainText(/Version 8\.4\.28.*8\.4\.29 is available.*Used by \d+ sites/s);
  await page.getByRole('tab', { name: 'Tools and protection' }).click();
  await expect(page.getByRole('listitem').filter({ hasText: 'Git' })).toContainText('Version 2.43.0');
  await page.getByRole('button', { name: 'Update WP-CLI' }).click();
  await expect(page.getByRole('dialog', { name: 'Installation' })).toBeVisible();
});

test('server: the panel updates itself', async ({ page, start }) => {
  await start();
  await page.goto('/system/updates');
  await expect(page.getByText('so 0.1.0 is running again')).toBeVisible();
  await page.getByLabel('Not before').selectOption('02:00');
  await page.getByRole('button', { name: 'Save', exact: true }).click();
  await identify(page);
  await expect(page.getByText('Saved', { exact: true })).toBeVisible();
  await page.getByRole('button', { name: 'Update BulwarkCP' }).click();
  await expect(dialog(page)).toContainText('the old one comes back by itself');
  await dialog(page).getByRole('button', { name: 'Update now' }).click();
  await expect(page.getByText('BulwarkCP is now version 0.2.0.')).toBeVisible({ timeout: 15_000 });
  await expectAccessible(page);
});

test('an update of the panel asks again while a backup runs', async ({ page, start }) => {
  await start();
  await page.goto('/system/updates');
  await page.getByRole('button', { name: 'Update BulwarkCP' }).click();
  const { csrf } = await (await page.request.get('/api/session')).json();
  await page.request.post('/api/reauth', { headers: { 'X-CSRF-Token': csrf }, data: { code: '123456' } });
  expect((await page.request.post('/api/sites/1/backups', { headers: { 'X-CSRF-Token': csrf } })).status()).toBe(202);
  await dialog(page).getByRole('button', { name: 'Update now' }).click();
  await expect(dialog(page)).toContainText('the update would cut it off');
  await dialog(page).getByRole('button', { name: 'Cancel' }).click();
  await expect(page.getByRole('button', { name: 'Update BulwarkCP' })).toBeVisible();
});

test('security: explains, then fixes', async ({ page, start }) => {
  await start();
  await page.goto('/security');
  await page.getByRole('button', { name: 'Explain Security updates are waiting' }).click();
  await expect(dialog(page)).toContainText('goes to Anthropic');
  await dialog(page).getByRole('button', { name: 'I understand, continue' }).click();
  await expect(dialog(page)).toContainText('PHP-FPM is not running');
  await expectAccessible(page);
  await page.keyboard.press('Escape');
  await page.getByRole('button', { name: 'Install fail2ban' }).click();
  await identify(page);
  await expect(page.getByRole('complementary', { name: 'Jobs' })).toBeVisible();
});

test('audit log: filter, details, older entries', async ({ page, start }) => {
  await start();
  await page.goto('/audit');
  await settled(page);
  await expect(page.getByRole('row')).toHaveCount(101);
  await page.getByRole('button', { name: 'Load older entries' }).click();
  await expect(page.getByRole('row')).toHaveCount(201);
  await page.getByRole('searchbox').fill('deploy');
  await expect(page.getByRole('row').nth(1)).toContainText('Deploy script');
  await page.getByRole('button', { name: 'Create API token' }).first().click();
  await expect(dialog(page)).toContainText('hsts');
  await expect(dialog(page)).toContainText(/198\.51\.100\.24\s*Germany/);
  await expectAccessible(page);
  await page.keyboard.press('Escape');
  await expect(page.getByRole('row').nth(1).getByRole('img', { name: 'Germany' })).toBeVisible();
  await page.setViewportSize({ width: 360, height: 740 });
  await expect(page.getByRole('row').nth(1).getByRole('img', { name: 'Germany' })).toBeVisible();
  await page.getByRole('searchbox').fill('nothing like this');
  await expect(page.getByText('Nothing matches the filter')).toBeVisible();
});

test('monitoring: uptime check and a channel whose test fails', async ({ page, start }) => {
  await start();
  await page.goto('/monitoring/uptime');
  await page.getByRole('button', { name: 'Add check' }).click();
  await dialog(page).getByLabel('Address').fill('https://new.example.com/');
  await dialog(page).getByRole('button', { name: 'Save check' }).click();
  await expect(page.getByText('https://new.example.com/')).toBeVisible();
  await page.goto('/monitoring/channels');
  await page.getByRole('button', { name: 'Add channel' }).click();
  await dialog(page).getByLabel('Name', { exact: true }).fill('Hook');
  await dialog(page).getByLabel('Send by').selectOption('webhook');
  await dialog(page).getByRole('button', { name: 'Save channel' }).click();
  await expect(dialog(page)).toContainText('Fill in this field.');
  await dialog(page).getByLabel('Address').fill('https://hooks.example.com/x');
  await expectAccessible(page);
  await dialog(page).getByRole('button', { name: 'Save channel' }).click();
  await identify(page);
  await page.getByRole('button', { name: 'Send test to Hook' }).click();
  await expect(page.getByText(/Last message failed/)).toBeVisible();
});

test('users: invite with a link shown once, delete after typing the address', async ({ page, start }) => {
  await start();
  await page.goto('/users');
  await page.getByRole('button', { name: 'Invite a person' }).click();
  await dialog(page).getByLabel('Email').fill('new@example.com');
  await dialog(page).getByRole('button', { name: 'Create link' }).click();
  await expect(dialog(page)).toContainText('Choose at least one site');
  await dialog(page).getByRole('checkbox').first().check();
  await expectAccessible(page);
  await dialog(page).getByRole('button', { name: 'Create link' }).click();
  await identify(page);
  await expect(dialog(page)).toContainText('#invite-3f9c0a77');
  await page.getByRole('button', { name: 'Done' }).click();
  await page.getByRole('button', { name: 'Actions for Dana Dev' }).click();
  await page.getByRole('menuitem', { name: 'Delete account' }).click();
  await dialog(page).getByRole('textbox').fill('Dana Dev');
  await dialog(page).getByRole('button', { name: 'Delete account' }).click();
  await expect(page.getByText('Dana Dev')).toHaveCount(0);
});

test('assistant: notice once, answer as harmless text, stop, delete', async ({ page, start }) => {
  await start();
  const outside: string[] = [];
  page.on('request', (request) => new URL(request.url()).hostname !== 'localhost' && outside.push(request.url()));
  await page.goto('/sites');
  await page.getByRole('button', { name: 'Assistant' }).click();
  const panel = page.getByRole('complementary', { name: 'Assistant' });
  await panel.getByRole('button', { name: 'I understand, continue' }).click();
  await panel.getByLabel('Your question').fill('Why is legacy down?');
  await page.keyboard.press('Enter');
  await expect(panel.getByRole('link', { name: 'https://www.php.net/' })).toBeVisible();
  await expect(panel).toContainText('<img src=x onerror=alert(1)>');
  await expect(panel.locator('img')).toHaveCount(0);
  await expect(panel.getByRole('button', { name: 'Approve and run' })).toBeVisible();
  await expectAccessible(page);
  await panel.getByLabel('Your question').fill('Please wait a bit');
  await page.keyboard.press('Enter');
  await panel.getByRole('button', { name: 'Stop' }).click();
  await expect(panel.getByText('Stopped.')).toBeVisible();
  await panel.getByLabel('Your question').fill('Go on');
  await page.keyboard.press('Enter');
  await expect(panel.getByRole('button', { name: 'Stop' })).toHaveCount(0);
  await expect(panel.getByText('Please wait a bit')).toBeVisible();
  await panel.getByLabel('Your question').fill('over budget');
  await page.keyboard.press('Enter');
  await expect(panel.getByRole('alert').getByRole('link', { name: 'Open settings' })).toHaveAttribute('href', '/agents/settings');
  await panel.getByLabel('Your question').fill('is it full?');
  await page.keyboard.press('Enter');
  await panel.getByRole('button', { name: 'New conversation' }).last().click();
  await expect(panel.getByRole('alert')).toHaveCount(0);
  await expect(panel.getByLabel('Your question')).toHaveValue('is it full?');
  await panel.getByLabel('Your question').fill('an error please');
  await page.keyboard.press('Enter');
  await expect(panel.getByRole('alert')).toContainText('Too many questions');
  await expect(panel.getByLabel('Your question')).toHaveValue('an error please');
  await panel.getByRole('button', { name: 'Conversations' }).click();
  await panel.getByRole('button', { name: /^Delete “Why does/ }).click();
  await dialog(page).getByRole('button', { name: 'Delete conversation' }).click();
  await expect(panel.getByText('Why does legacy.example.com return 502?')).toHaveCount(0);
  await page.reload();
  await page.getByRole('button', { name: 'Assistant' }).click();
  await expect(panel.getByLabel('Your question')).toBeVisible();
  expect(outside).toEqual([]);
});

test('proposed changes: a destructive one needs the name of the site', async ({ page, start }) => {
  await start();
  await page.goto('/agents');
  const card = (name: string) => page.getByRole('article').filter({ hasText: name });
  await expect(card('Remove an unknown setting').getByText(/left to decide/)).toBeVisible();
  await card('Remove an unknown setting').getByRole('button', { name: 'Reject' }).click();
  await expect(card('Remove an unknown setting')).toHaveCount(0);
  await card('Move the site legacy').getByRole('button', { name: 'Approve and run' }).click();
  await dialog(page).getByRole('textbox').fill('legacy');
  await dialog(page).getByRole('button', { name: 'Approve and run' }).click();
  await expect(page.getByText('Nothing to decide')).toBeVisible();
  await page.getByRole('link', { name: 'Give shop more PHP workers' }).click();
  await expect(page).toHaveURL('/agents?change=4');
  await expect(dialog(page).getByRole('button', { name: 'Undo' })).toBeVisible();
  await expectAccessible(page);
  await page.keyboard.press('Escape');
  await expect(page).toHaveURL('/agents');
  await page.goto('/agents?change=999');
  await expect(dialog(page)).toContainText('doesn’t exist any more');
  await page.goto('/monitoring/alerts');
  await page.getByRole('link', { name: 'An AI change waits for approval' }).click();
  await expect(page).toHaveURL('/agents?change=1');
});

test('agents: add one, token shown once, pause all', async ({ page, start }) => {
  await start();
  await page.goto('/agents/access');
  await page.getByRole('button', { name: 'Add agent' }).click();
  await dialog(page).getByLabel('Name', { exact: true }).fill('Deployer');
  await dialog(page).getByRole('checkbox').first().check();
  await dialog(page).getByLabel('Everyday actions').selectOption({ label: 'On its own' });
  await expectAccessible(page);
  await dialog(page).getByRole('button', { name: 'Save agent' }).click();
  await identify(page);
  await expect(dialog(page)).toContainText('bcpa_5d1e0b7c9a3f42e8');
  await page.getByRole('button', { name: 'Done' }).click();
  await expect(page.getByRole('listitem').filter({ hasText: 'Deployer' })).toContainText('Restarts, backups and other everyday actions (on its own)');
  await page.getByRole('button', { name: 'Actions for Night watch' }).click();
  await page.getByRole('menuitem', { name: 'Change rules' }).click();
  await expect(dialog(page).getByLabel('Rules')).toHaveValue(/deny: \[get_site_logs\]/);
  await dialog(page).getByRole('button', { name: 'Cancel' }).click();
  await page.getByRole('button', { name: 'Stop all AI' }).click();
  await dialog(page).getByRole('button', { name: 'Stop all AI' }).click();
  await expect(page.getByRole('button', { name: /^Resume/ })).toHaveCount(3);
});

test('less rights and features that are off: nothing forbidden is asked for', async ({ page, start }) => {
  test.slow(); // 52 pages
  const refused: string[] = [];
  page.on('response', (response) => response.status() === 403 && refused.push(response.url()));
  for (const options of [{ role: 'viewer' }, { role: 'developer' }, { role: 'admin' }, { features: 'none' }]) {
    await start(options);
    for (const path of ['/settings', '/settings/access', '/system', '/system/processes', '/security', '/audit', '/monitoring/uptime', '/monitoring/channels', '/users', '/agents', '/agents/access', '/agents/activity', '/agents/settings']) {
      await page.goto(path);
      await settled(page);
    }
  }
  expect(refused).toEqual([]);
});

test('the session is refreshed at once while the recovery codes stay', async ({ page, start }) => {
  await start({ state: 'enroll' });
  await page.goto('/enroll');
  await page.getByRole('button', { name: 'Set up an app' }).click();
  await page.getByRole('textbox', { name: /code/i }).fill('123456');
  const refreshed = page.waitForResponse((response) => response.url().endsWith('/api/session'));
  await page.keyboard.press('Enter');
  await refreshed;
  await expect(page.getByText('k0tz-4mq0-x7wd-p0hr')).toBeVisible();
  await expect(page).toHaveURL('/enroll');
  const download = page.waitForEvent('download');
  await page.getByRole('button', { name: 'Download' }).click();
  expect((await download).suggestedFilename()).toBe('bulwarkcp-recovery-codes.txt');
  await page.getByRole('checkbox').check();
  await page.getByRole('button', { name: 'Continue' }).click();
  await expect(page.getByRole('heading', { level: 1, name: 'Overview' })).toBeVisible();
});

test('an open invitation can be revoked', async ({ page, start }) => {
  await start();
  await page.goto('/users');
  const list = page.getByRole('region', { name: 'Open invitations' });
  await list.getByRole('button', { name: 'Revoke the invitation for ne***n@e***e.com' }).click();
  await expect(page.getByText('Invitation revoked')).toBeVisible();
  await expect(list).toHaveCount(0);
});

test('cron of all sites, with the way to each', async ({ page, start }) => {
  await start();
  await page.goto('/system/cron');
  const failed = page.getByRole('row', { name: /Nightly report/ });
  await expect(failed).toContainText('ended with code 255');
  await page.getByRole('searchbox', { name: 'Filter commands' }).fill('queue');
  await expect(failed).toHaveCount(0);
  await expectAccessible(page);
  await page.getByRole('link', { name: 'shop', exact: true }).click();
  await expect(page).toHaveURL(/\/sites\/1\/cron$/);
});

test('firewall: blocked addresses, unblock one', async ({ page, start }) => {
  await start();
  await page.goto('/firewall?tab=bans');
  await settled(page);
  const bans = page.getByRole('region', { name: 'Blocked addresses' });
  await expect(bans.getByText('2 addresses blocked now, 14 in the last 24 hours.')).toBeVisible();
  await expect(bans.getByText('Failed SSH sign-ins').first()).toBeVisible();
  await expect(bans.getByText('Scanned for security holes')).toBeVisible();
  const probes = bans.getByRole('checkbox', { name: 'Block scans for security holes' });
  await expect(probes).toBeChecked();
  await probes.click();
  await expect(page.getByText('Scans are no longer blocked')).toBeVisible();
  await expect(probes).not.toBeChecked();
  await bans.getByRole('button', { name: 'Unblock 203.0.113.77' }).click();
  await expect(page.getByText('203.0.113.77 may connect again')).toBeVisible();
  await expect(bans.getByRole('button', { name: /^Unblock/ })).toHaveCount(1);
  await expectAccessible(page);
});

test('settings: PHP goes back after errors unless switched off', async ({ page, start }) => {
  await start();
  await page.goto('/settings');
  await settled(page);
  const box = page.getByRole('checkbox', { name: 'Undo faulty PHP updates' });
  await expect(box).toBeChecked();
  await box.uncheck();
  await page.getByRole('button', { name: 'Save settings' }).click();
  await identify(page);
  await expect(page.getByText('Settings saved')).toBeVisible();
  await page.reload();
  await expect(box).not.toBeChecked();
});

test('firewall: block a country and a network', async ({ page, start }) => {
  await start();
  await page.goto('/firewall?tab=blocks');
  await settled(page);
  const section = page.locator('section', { has: page.getByRole('heading', { name: 'Blocked countries and networks' }) });
  await expect(section).toContainText('North Korea');
  await section.getByRole('button', { name: /^Change/ }).click();
  await dialog(page).getByLabel('Find a country').fill('russ');
  await dialog(page).getByRole('checkbox', { name: 'Russia' }).check();
  await expect(dialog(page).getByText('Blocked: North Korea, Russia')).toBeVisible();
  await dialog(page).getByLabel('Networks').fill('nonsense');
  await dialog(page).getByRole('button', { name: 'Save' }).click();
  await expect(dialog(page).getByText('nonsense is not an IP address or network.')).toBeVisible();
  await dialog(page).getByLabel('Networks').fill('198.51.100.0/24');
  await dialog(page).getByRole('checkbox', { name: 'Also block websites and panel' }).check();
  await expect(dialog(page).getByText(/Certificates of your sites may not renew/)).toBeVisible();
  await expectAccessible(page);
  await dialog(page).getByRole('button', { name: 'Save' }).click();
  await identify(page);
  await expect(section).toContainText('Russia');
  await expect(section).toContainText('198.51.100.0/24');
});

test('assistant settings: money instead of tokens, own server, new consent', async ({ page, start }) => {
  await start();
  await page.goto('/agents/settings');
  await expect(page.getByText('Used this month: $4.13')).toBeVisible();
  await expect(page.getByLabel('Model for conversations').locator('option:checked')).toHaveText('Claude Opus 5.6: $4 in, $20 out');
  await page.getByLabel('Budget per month in US dollars').fill('lots');
  await page.getByRole('button', { name: 'Save settings' }).click();
  await expect(page.getByText('Enter an amount such as 20 or 7.50.')).toBeVisible();
  await page.getByLabel('Budget per month in US dollars').fill('7.50');
  await page.getByLabel('Provider', { exact: true }).selectOption('own');
  await page.getByRole('button', { name: 'Enter address' }).click();
  await dialog(page).getByLabel('Address of the server').fill('http://10.0.0.5:11434/');
  await dialog(page).getByRole('button', { name: 'Save provider' }).click();
  await identify(page);
  await expect(page.getByText('Provider saved')).toBeVisible();
  const agree = page.getByLabel('I agree that this data is sent to http://10.0.0.5:11434');
  await expect(agree).not.toBeChecked();
  await expect(page.getByText('goes to the server whose address you enter')).toBeVisible();
  await page.getByLabel('Model for conversations').fill('qwen3:8b');
  await agree.check();
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Save settings' }).click();
  await expect(page.getByText('Settings saved')).toBeVisible();
  await expect(page.getByLabel('Budget per month in US dollars')).toHaveValue('7.5');
});

test('an app connects through the browser, and is disconnected again', async ({ page, start }) => {
  await start();
  const app = new URLSearchParams({ response_type: 'code', client_id: 'https://app.example.com/client.json', redirect_uri: 'http://localhost:4174/theme.js', code_challenge: 'x'.repeat(43), code_challenge_method: 'S256', state: 's1', resource: 'http://localhost/api/mcp' });
  // The page of the app itself: WebKit shows a plain script with styles of its own, which our policy refuses.
  await page.route(/theme\.js\?code=/, (route) => route.fulfill({ contentType: 'text/html', body: 'Connected' }));
  await page.goto(`/connect?${app}`);
  await expect(page.getByRole('heading', { name: 'Claude Code wants to work on this server' })).toBeVisible();
  await expect(page.getByText('localhost (a program on your computer)')).toBeVisible();
  await expect(page.getByText('This agent is in use.')).toBeVisible();
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Cancel' }).click();
  await expect(page.getByText('Nothing was connected.')).toBeVisible();
  await page.reload();
  await page.getByRole('button', { name: 'Allow' }).click();
  await identify(page);
  await page.waitForURL(/theme\.js\?code=mock&state=s1/);
  app.set('code_challenge_method', 'plain');
  await page.goto(`/connect?${app}`);
  await expect(page.getByText('This request to connect can’t be used')).toBeVisible();
  await page.goto('/agents/access');
  await expect(page.getByText('Connected app: Claude Code')).toBeVisible();
  await expect(page.getByText('"bulwarkcp",')).toBeVisible();
  await page.getByRole('button', { name: 'Actions for Ops agent' }).click();
  await page.getByRole('menuitem', { name: 'Disconnect' }).click();
  await dialog(page).getByRole('button', { name: 'Disconnect' }).click();
  await expect(page.getByText('Agent disconnected')).toBeVisible();
  await expect(page.getByText('Connected app: Claude Code')).toHaveCount(0);
});

test('assistant: starts from an alert, shows its steps, carries on after a decision', async ({ page, start }) => {
  await start();
  await page.goto('/monitoring/alerts');
  await page.getByRole('button', { name: /^Ask the assistant: / }).first().click();
  const panel = page.getByRole('complementary', { name: 'Assistant' });
  await expect(panel.getByText(/What does this alert mean/)).toHaveCount(0);
  await panel.getByRole('button', { name: 'I understand, continue' }).click();
  await expect(panel.getByText(/What does this alert mean/)).toBeVisible();
  const similar = panel.getByLabel('Allow similar changes for an hour');
  await similar.check();
  await expectAccessible(page);
  await panel.getByRole('button', { name: 'Approve and run' }).click();
  await panel.getByRole('button', { name: 'Let the assistant carry on' }).click();
  await expect(panel.getByText('I decided about your proposal.')).toBeVisible();
  await expect(panel.getByRole('button', { name: 'Stop' })).toHaveCount(0);
  await panel.getByLabel('Your question').fill('Please wait a bit');
  await page.keyboard.press('Enter');
  await expect(panel.getByText('Reading the log of the site')).toBeVisible();
});

test('a described rule fills the form, a wrong draft does not', async ({ page, start }) => {
  await start();
  await page.goto('/firewall');
  await page.getByRole('button', { name: 'Open a port' }).first().click();
  await dialog(page).getByRole('button', { name: 'Describe it' }).click();
  await dialog(page).getByRole('button', { name: 'I understand, continue' }).click();
  await dialog(page).getByLabel('What do you need?').fill('something impossible');
  await dialog(page).getByRole('button', { name: 'Create draft' }).click();
  await expect(dialog(page)).toContainText('This draft can’t be used: The rule is not allowed.');
  await expect(dialog(page).getByLabel('Port', { exact: true })).toHaveValue('');
  await dialog(page).getByLabel('What do you need?').fill('PostgreSQL only for our office');
  await page.keyboard.press('Enter');
  await expect(dialog(page).getByLabel('Port', { exact: true })).toHaveValue('5432');
  await expect(dialog(page).getByRole('textbox', { name: 'Addresses' })).toHaveValue('203.0.113.7');
  await expectAccessible(page);
});

test('known holes: a list by site that can be switched off', async ({ page, start }) => {
  await start();
  await page.goto('/security');
  const list = page.getByRole('table', { name: /shop/ });
  await expect(list.getByRole('row').nth(1)).toContainText('typo3/cms-core');
  await expect(list.getByRole('row').nth(1)).toContainText('14.3.14');
  await expect(page.getByText('No known holes in 61 packages.')).toBeVisible();
  await expectAccessible(page);
  const toggle = page.getByRole('switch', { name: 'Look for known holes once a day' });
  await toggle.click();
  await expect(toggle).not.toBeChecked();
  await expect(list).toBeHidden();
  await toggle.click();
  await expect(list).toBeVisible();
});

test('sign-in pages of a site: a limit needs a path', async ({ page, start }) => {
  await start();
  await page.goto('/sites/1/settings?tab=access');
  const paths = page.getByLabel('Paths that the forms are sent to');
  await expect(paths).toHaveValue('/wp-login.php\n/xmlrpc.php');
  await paths.fill('');
  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByText('Enter at least one path where people sign in, such as /login.')).toBeVisible();
  await paths.fill('/login');
  await expectAccessible(page);
  await page.getByRole('button', { name: 'Save changes' }).click();
  await expect(page.getByText('You have unsaved changes')).toHaveCount(0);
});
