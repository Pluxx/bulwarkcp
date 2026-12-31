import type { components, operations } from '../src/lib/api/schema.d.ts';
import { history, valueAt } from './metrics.ts';
import { adminHandlers, mockServices } from './admin.ts';
import { attackHandlers } from './attacks.ts';
import { aiHandlers } from './ai.ts';
import { assistantHandlers } from './assistant.ts';
import { terminalHandlers } from './terminal.ts';
import { benchmark } from './benchmark.ts';
import { backupHandlers } from './backups.ts';
import { boardHandlers } from './board.ts';
import { codingHandlers } from './coding.ts';
import type { FileTree } from './sites.ts';
import { careHandlers, catalogOf } from './care.ts';
import { dailyServerHandlers } from './daily-server.ts';
import { certificateHandlers } from './certificates.ts';
import { appHandlers, appStack } from './container-apps.ts';
import { databaseHandlers, frankenVersion, mockComponents } from './databases.ts';
import { driveHandlers } from './drives.ts';
import { dockerHandlers } from './docker.ts';
import { firewallHandlers } from './firewall.ts';
import { historyHandlers } from './history.ts';
import { logCheckHandlers } from './logcheck.ts';
import { moduleHandlers, modulesOf } from './modules.ts';
import { panelUpdateHandlers } from './panel-update.ts';
import { dailySiteHandlers } from './site-daily.ts';
import { siteHandlers } from './sites.ts';
import { vpnHandlers } from './vpn.ts';
import { DAY, MIB } from './shared.ts';
import { mustFinish, type World } from './world.ts';

type S = components['schemas'];
export class MockError extends Error {
  status: number;
  code: string;
  field: string | undefined;
  constructor(status: number, code: string, message: string, field?: string) {
    super(message);
    this.status = status;
    this.code = code;
    this.field = field;
  }
}
/** `tree`: the files of a workspace, for the handlers it shares with sites. */
export type Call = { world: World; params: Record<string, string>; query: URLSearchParams; body: any; tree?: FileTree };
export type Handler = (call: Call) => unknown;

export function find<T extends { id: number }>(list: T[], id: string | number | undefined): T {
  const item = list.find((x) => x.id === Number(id));
  if (!item) throw new MockError(404, 'not_found', 'Not found.');
  return item;
}
export const drop = <T extends { id: number }>(list: T[], id: string | undefined) => void list.splice(list.indexOf(find(list, id)), 1);

/** What the signed-in customer has and may have; nothing for the other roles. */
export function customerOf({ user, limits, sites, databases }: World): { customer?: S['CustomerAccount'] } {
  if (user.role !== 'customer') return {};
  const backups = sites.length ? 1229 * MIB : 0;
  return { customer: { limits, sites: sites.length, databases: databases.length, disk_bytes: [...sites.map((s) => s.disk_bytes), ...databases.map((d) => d.size)].reduce((sum, size) => sum + size, backups), backup_bytes: backups } };
}
const refuse = (text: string) => new MockError(403, 'customer_limit', `${text} Ask your administrator for more.`);

/** Everybody else doesn't even learn whether it is on. */
const mayCheckLogs = ({ user }: World) => user.role === 'owner' || user.role === 'admin';

function sessionInfo(world: World): S['SessionInfo'] {
  const { session, features, settings } = world;
  const user = { ...world.user, ...customerOf(world), ...(session.state === 'second_factor' && { id: 0, email: '', name: '' }) }; // like the server
  return {
    state: session.state, csrf: session.csrf, version: '0.1.0', passkey_supported: true, features: session.state === 'full' ? [...features].filter((name) => name !== 'logcheck' || mayCheckLogs(world)) : [], hostname: settings.hostname, languages: settings.languages,
    ...(session.state !== 'anonymous' && session.state !== 'setup' && { user }),
    ...(session.state === 'full' && { email_minutes: world.emailMinutes, reauth_until: settings.confirm_actions === false ? world.now() + 365 * DAY : session.reauthUntil, ldb: features.has('databases'), auto_certificates: settings.auto_certificates !== false && !world.care.split(',').includes('nocertificates') }),
  };
}

/** Runs through its log lines and then ends; "fail" in the title makes it fail. */
export function startJob(world: World, kind: string, title: string, { siteId, stackId, fails, pace = 250, onDone, onFail }: { /** Milliseconds for each line of its log. */ pace?: number; siteId?: number; stackId?: number; /** Its error. */ fails?: string; onDone?: (job: S['Job']) => void; onFail?: () => void } = {}): S['JobRef'] {
  const id = world.id();
  const job: S['Job'] = { id, kind, title, state: 'queued', cancelable: !mustFinish(kind), actor: world.user.email, error: '', run_after: 0, created_at: world.now(), started_at: 0, finished_at: 0, ...(siteId && { site_id: siteId }), ...(stackId && { stack_id: stackId }) };
  world.jobs.unshift(job);
  const log: string[] = [];
  world.logs.set(id, log);
  const announce = () => world.emit('job', { id, kind, title, state: job.state, error: job.error, site_id: siteId ?? null, stack_id: stackId ?? null }, siteId ?? null);
  const lines = ['Checking the input', 'Writing the configuration', 'Testing the configuration', 'Reloading services', 'warning: this is only the mock server', 'Finished'];
  const step = () => {
    if (job.state === 'canceled') return;
    if (job.state === 'queued') {
      Object.assign(job, { state: 'running', started_at: world.now() });
      announce();
    }
    const line = lines.shift();
    if (line) {
      log.push(line);
      world.emit('job.log', { id, lines: [line] }, siteId ?? null);
      setTimeout(step, pace).unref();
      return;
    }
    const failed = Boolean(fails) || /fail/i.test(title);
    Object.assign(job, { state: failed ? 'failed' : 'done', cancelable: false, finished_at: world.now(), error: failed ? (fails ?? 'The mock job was asked to fail.') : '' });
    if (failed) onFail?.();
    else onDone?.(job);
    announce();
  };
  setTimeout(step, 150).unref();
  return { job_id: id };
}

function login(world: World, state: S['SessionInfo']['state']) {
  Object.assign(world.session, { state, csrf: `csrf-${world.id()}`, reauthUntil: state === 'full' ? world.now() + 600 : 0 });
  return sessionInfo(world);
}
const checkCode = (code: string) => {
  if (code !== '123456') throw new MockError(401, 'invalid', 'The code is wrong or was used already.', 'code');
};

function siteSummary({ id, name, config, state, disk_bytes, created_at, trashed_at, certificate, parent_id, container_app }: S['Site']): S['SiteSummary'] {
  const days = certificate ? (certificate.not_after - Date.now() / 1000) / DAY : 0;
  return {
    id, name, domain: config.domains[0] ?? name, kind: config.kind, state, tls: !certificate ? 'none' : days < 0 ? 'expired' : days < 14 ? 'expiring' : 'valid', disk_bytes, requests_24h: (id * 7919) % 90_000, errors_24h: (id * 31) % 60, created_at, trashed_at,
    ...(config.php_version && { php_version: config.php_version }), ...(parent_id && { parent_id }), ...(container_app && { container_app }),
  };
}
function marked(world: World, key: string) {
  const { tags, favourite } = world.marks[key] ?? {};
  return { ...(tags?.length && { tags }), ...(favourite && { favourite }) };
}
/** Shaped like the server's: one path on white. */
export function qrSvg(): string {
  const cells: string[] = [];
  const finder = (x: number, y: number) => cells.push(`M${x} ${y}h7v7h-7zm1 1v5h5v-5zm1 1h3v3h-3z`);
  finder(4, 4), finder(22, 4), finder(4, 22);
  for (let y = 0; y < 25; y++) for (let x = 0; x < 25; x++) if (!((x < 8 && y < 8) || (x > 16 && y < 8) || (x < 8 && y > 16)) && (x * 7 + y * 13 + x * y) % 3 === 0) cells.push(`M${x + 4} ${y + 4}h1v1h-1z`);
  return `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 33 33" shape-rendering="crispEdges"><path fill="#fff" d="M0 0h33v33H0z"/><path fill="#000" fill-rule="evenodd" d="${cells.join('')}"/></svg>`;
}
const recoveryCodes = () => ({ codes: Array.from({ length: 10 }, (_, i) => `k${i}tz-4mq${i}-x7wd-p${i}hr`) });

/** One handler per operation. Operations without one start a job, answer 204 or an example of their schema. */
export const handlers: { [Id in keyof operations]?: Handler } = {
  removeSiteCertificate({ world, params }) {
    const site = find(world.sites, params.site_id);
    if (!site.certificate) throw new MockError(409, 'no_certificate', 'This site has no certificate.');
    return startJob(world, 'site.apply', `Switch off HTTPS for ${site.name}`, { siteId: site.id, onDone: () => ((site.certificate = undefined), world.emit('certificate', {}), world.emit('site', { id: site.id }, site.id)) });
  },
  getSession: ({ world }) => sessionInfo(world),
  setup({ world, body }) {
    if (body.token === 'expired') throw new MockError(400, 'invalid', 'This link was used already or is too old. Create a new one on the server.');
    Object.assign(world.user, { name: body.name, email: body.email, totp: false, passkeys: 0 });
    return login(world, 'enroll');
  },
  login({ world, body }) {
    if (body.password === 'wrong') throw new MockError(401, 'invalid', 'Email or password is wrong.');
    world.user = world.users.find(({ email }) => email === body.email) ?? world.user;
    return login(world, 'second_factor');
  },
  loginTotp: ({ world, body }) => (checkCode(body.code), login(world, 'full')),
  loginRecovery: ({ world }) => login(world, 'full'),
  logout: ({ world }) => void login(world, 'anonymous'),
  reauth({ world, body }) {
    if (world.user.totp) checkCode(body.code ?? '');
    else if (world.user.passkeys) throw new MockError(403, 'passkey_required', 'Confirm with your passkey.');
    else if (!body.password || body.password === 'wrong') throw new MockError(401, 'invalid', 'The password is wrong.', 'password');
    world.session.reauthUntil = world.now() + 600;
    return sessionInfo(world);
  },
  changePassword({ world, body }) {
    if (body.current === 'wrong') throw new MockError(400, 'invalid', 'The current password is wrong.', 'current');
    if (body.delete_tokens !== false) world.tokens = [];
  },
  setDisplay: ({ world, body }) => void (world.emailMinutes = body.email_minutes),
  totpBegin: () => ({ secret: 'JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP', uri: 'otpauth://totp/BulwarkCP:owner@example.com?secret=JBSWY3DPEHPK3PXP&issuer=BulwarkCP', qr_svg: qrSvg() }),
  totpConfirm({ world, body }) {
    checkCode(body.code);
    world.user.totp = true;
    if (world.session.state === 'enroll') login(world, 'full');
    return recoveryCodes();
  },
  totpDisable: ({ world }) => void (world.user.totp = false),
  newRecoveryCodes: recoveryCodes,
  listPasskeys: ({ world }) => world.passkeys,
  deletePasskey: ({ world, params }) => (drop(world.passkeys, params.id), void (world.user.passkeys = world.passkeys.length)),
  listSessions: ({ world }) => world.sessions,
  deleteSession: ({ world, params }) => drop(world.sessions, params.id),
  listTokens: ({ world }) => world.tokens,
  createToken({ world, body }) {
    const id = world.id();
    world.tokens.push({ id, name: body.name, read_only: body.read_only, expires_at: world.now() + body.days * DAY, created_at: world.now(), last_used_at: 0 });
    return { id, token: 'bcp_9f2c7a41d0e84b6fa35c1d7be2084f96' };
  },
  deleteToken: ({ world, params }) => drop(world.tokens, params.id),
  listUsers: ({ world }) => world.users,
  updateUser({ world, params, body: { customer: limits, ...body } }) {
    const user = find(world.users, params.id);
    if ((body.role === 'customer') !== Boolean(limits)) throw new MockError(422, 'invalid', 'Enter the limits of the customer.', 'customer');
    Object.assign(user, body, { customer: limits && { sites: body.site_ids.length, databases: 0, disk_bytes: 0, backup_bytes: 0, ...user.customer, limits } });
  },
  deleteUser: ({ world, params }) => drop(world.users, params.id),
  getDashboard: ({ world }): S['Dashboard'] => ({
    ...customerOf(world),
    sites: world.sites.filter((s) => s.state !== 'trashed').length, sites_failed: world.sites.filter((s) => s.state === 'failed').length, stacks: world.stacks.length, stacks_running: world.stacks.filter(({ state }) => state === 'active').length, stacks_troubled: world.stacks.filter(({ state }) => state === 'failed').length, databases: world.databases.length,
    certificates_expiring: 1, ...(world.user.role === 'customer' ? { updates: 0, security_updates: 0, reboot_required: false } : { updates: 11, security_updates: 4, reboot_required: true, ...(world.user.role !== 'viewer' && world.user.role !== 'developer' && { last_visit: { at: Math.floor(Date.now() / 1000) - 50_000, failed_sign_ins: 12 } }) }), alerts: world.alerts.filter((a) => !a.resolved_at), jobs: world.jobs.slice(0, 8),
    ...(world.user.role !== 'customer' && { now: Object.fromEntries(world.catalog.filter((m) => m.enabled).map((m) => [m.id, valueAt(m, world.now())])) }),
  }),
  getMetrics({ world, query }) {
    const ids = query.get('ids')?.split(',');
    return history(catalogOf(world).filter((m) => m.enabled && (!ids || ids.includes(m.id))), Number(query.get('hours') ?? 24), world.now());
  },
  listMetrics: ({ world }) => catalogOf(world).map(({ shape: _, ...metric }) => metric),
  selectMetrics({ world, body }) {
    for (const metric of catalogOf(world)) metric.enabled = body.enabled.includes(metric.id);
  },
  watchMetrics({ world, query }) {
    world.liveUntil = Date.now() + 30_000;
    world.liveEvery = Number(query.get('every') ?? 2);
  },
  search({ world, query }): S['SearchHit'][] {
    const q = (query.get('q') ?? '').toLowerCase();
    return [
      ...world.sites.filter((s) => s.state !== 'trashed').map((s) => ({ type: 'site', title: s.config.domains[0]!, detail: 'Site', href: `/sites/${s.id}` })),
      ...(world.features.has('docker') ? world.stacks.map((s) => ({ type: 'stack', title: s.name, detail: 'Docker stack', href: `/docker/${s.id}` })) : []),
      ...(world.features.has('databases') ? world.databases.map((d) => ({ type: 'database', title: d.name, detail: 'Database', href: `/databases?tab=${d.engine}` })) : []),
    ].filter((hit) => hit.title.includes(q)).slice(0, 20);
  },
  listJobs({ world, query }) {
    const [state, site, stack, before] = [query.get('state'), Number(query.get('site_id')), Number(query.get('stack_id')), Number(query.get('before'))];
    return world.jobs.filter((j) => (!state || j.state === state) && (!site || j.site_id === site) && (!stack || j.stack_id === stack) && (!before || j.id < before)).slice(0, 50);
  },
  getJob: ({ world, params }) => ({ job: find(world.jobs, params.id), log: world.logs.get(Number(params.id)) ?? [] }),
  cancelJob({ world, params }) {
    const job = find(world.jobs, params.id);
    Object.assign(job, { state: 'canceled', cancelable: false, finished_at: world.now() });
    world.emit('job', { id: job.id, kind: job.kind, title: job.title, state: job.state, error: '', site_id: job.site_id ?? null });
  },
  listSites: ({ world, query }) => world.sites.filter((s) => (s.state === 'trashed') === (query.get('trashed') === 'true')).map((s) => ({ ...siteSummary(s), ...marked(world, `site:${s.id}`) })),
  createSite({ world, body }) {
    const { customer } = customerOf(world);
    if (customer) {
      if (!['php', 'static'].includes(body.config.kind)) throw new MockError(422, 'invalid', 'Only an administrator can change this.', 'kind');
      if (customer.sites >= customer.limits.sites) throw refuse(`The limit of ${customer.limits.sites} sites is reached.`);
      body.config.limits = { memory_mb: customer.limits.memory_mb, cpu_percent: customer.limits.cpu_percent, tasks: 128 };
    }
    if (world.sites.some((s) => s.name === body.name)) throw new MockError(422, 'invalid', 'A site with this name exists already.', 'name');
    if (world.sites.some((s) => s.config.domains.includes(body.config.domains[0]))) throw new MockError(422, 'invalid', 'Another site uses this domain.', 'domains');
    if (body.app === 'wordpress' && !body.wordpress) throw new MockError(422, 'invalid', 'Enter the title and the administrator of the new WordPress.', 'wordpress');
    if (body.wordpress?.admin_user === 'taken') throw new MockError(422, 'invalid', 'Choose another name.', 'wordpress.admin_user');
    if (body.setup?.admin_user === 'taken') throw new MockError(422, 'invalid', 'Choose another name.', 'setup.admin_user');
    const site: S['Site'] = { id: world.id(), name: body.name, config: body.config, app: body.app ?? '', state: 'pending', last_error: '', disk_bytes: 0, created_at: world.now(), trashed_at: 0 };
    world.sites.push(site);
    return startJob(world, 'site.create', `Create ${body.config.domains[0]}`, {
      siteId: site.id,
      onDone() {
        site.state = 'active';
        if (body.certificate && body.config.domains[0].includes('away')) site.certificate = { id: world.id(), name: body.name, domains: body.config.domains, kind: 'acme', challenge: 'http-01', state: 'failed', issuer: '', not_after: 0, renew_at: world.now() + 600, last_error: 'The domain does not point to this server.', sites: [body.name] };
        world.emit('site', { id: site.id }, site.id);
      },
    });
  },
  getSiteTraffic({ world, query }): S['Traffic'] {
    const end = Math.floor(world.now() / 3600) * 3600;
    const hours = Array.from({ length: Number(query.get('hours') ?? 24) }, (_, i) => ({ hour: end - i * 3600, requests: 900 + ((i * 377) % 800), visitors: 120 + ((i * 37) % 90), bytes: (40 + i) * MIB, s2xx: 800, s3xx: 60, s4xx: 35, s5xx: i % 7 ? 0 : 3, avg_ms: 40 + (i % 9) * 6 })).filter((_, i) => i !== 5).reverse(); // like the server: no row for an hour without requests
    return { hours: query.get('only_paths') === 'true' ? [] : hours, top_paths: [{ path: '/', requests: 8210, errors: 0 }, { path: '/cart', requests: 2114, errors: 3 }, { path: '/wp-login.php', requests: 930, errors: 930 }] };
  },
  getSiteRequests({ world, params, query }): S['SiteRequests'] {
    const { config } = find(world.sites, params.site_id);
    const hours = Number(query.get('hours') ?? 24);
    const step = hours <= 48 ? 300 : hours <= 168 ? 3600 : hours <= 720 ? 7200 : 21_600;
    const until = world.now();
    const since = Math.floor((until - hours * 3600) / step) * step;
    // The last name gets a request only now and then, and the site without a certificate none at all.
    const names = [...config.domains, ''];
    const at = Array.from({ length: Math.ceil((until - since) / step) }, (_, i) => since + i * step);
    const pointsOf = (name: string) => at.flatMap((time, i): S['RequestPoint'][] => {
      if (params.site_id === '2' || (!name && i % 9)) return [];
      const requests = name ? Math.round((step / 300) * (60 + 40 * Math.sin(time / 14_000) + ((i * 37) % 23))) : 3;
      const [s3xx, s4xx, s5xx] = [Math.round(requests / 12), name ? Math.round(requests / 25) : 3, i % 31 ? 0 : 2];
      return [{ at: time, requests, bytes: requests * 41_000, s2xx: Math.max(0, requests - s3xx - s4xx - s5xx), s3xx, s4xx, s5xx, avg_ms: 45 + ((i * 13) % 30) }];
    });
    const sum = (points: S['RequestPoint'][], key: keyof S['RequestPoint']) => points.reduce((total, point) => total + point[key], 0);
    const merged = (points: S['RequestPoint'][]) => at.flatMap((time): S['RequestPoint'][] => {
      const own = points.filter((point) => point.at === time);
      return own.length ? [{ ...own[0]!, ...Object.fromEntries((['requests', 'bytes', 's2xx', 's3xx', 's4xx', 's5xx'] as const).map((key) => [key, sum(own, key)])) }] : [];
    });
    const wanted = query.get('domain');
    return {
      step, since, until, points: merged(names.filter((name) => wanted === null || name === wanted).flatMap(pointsOf)),
      domains: names.map((name) => ({ name, points: pointsOf(name) })).filter(({ points }) => points.length)
        .map(({ name, points }) => ({ domain: name, requests: sum(points, 'requests'), bytes: sum(points, 'bytes'), s4xx: sum(points, 's4xx'), s5xx: sum(points, 's5xx'), avg_ms: 58 })),
    };
  },
  listDatabases: ({ world, query }) => world.databases.filter((d) => !query.get('site_id') || d.site_id === Number(query.get('site_id'))),
  dropDatabase: ({ world, params }) => startJob(world, 'database.drop', `Delete database ${find(world.databases, params.id).name}`, { onDone: () => (drop(world.databases, params.id), world.emit('database', {})) }),
  showDatabasePassword: () => ({ password: 'Vt3nR8qLw5ZkX2mB7cHd' }),
  listDnsAccounts: ({ world }) => world.dnsAccounts,
  deleteDnsAccount({ world, params }) {
    if (world.dnsRecords.some((record) => record.dns_account_id === Number(params.id))) throw new MockError(409, 'in_use', 'The panel keeps DNS records through this account. Remove those domains from the list first.');
    return drop(world.dnsAccounts, params.id);
  },
  listStacks: ({ world }) => world.stacks.map((s) => ({ ...s, ...marked(world, `stack:${s.id}`) })),
  getStack: ({ world, params }) => { const stack = find(world.stacks, params.id); return { ...stack, ...appStack(world, stack.id), modules: modulesOf(world, stack.recipe), can_warn: stack.recipe.startsWith('minecraft') }; },
  deleteStack: ({ world, params }) => startJob(world, 'stack.delete', `Delete ${find(world.stacks, params.id).name}`, { stackId: Number(params.id), onDone: () => (drop(world.stacks, params.id), world.emit('stack', {})) }),
  getStackLogs: ({ query }) => ({ lines: Array.from({ length: Math.min(Number(query.get('lines') ?? 200), 2000) }, (_, i) => `[01:0${i % 10}:12] [Server thread/INFO]: ${i % 40 === 7 ? `<Alex> ${'ha'.repeat(120)} <script>alert(1)</script>` : `There are ${i % 5} of a max of 20 players online`}`).filter((line) => line.includes(query.get('q') ?? '')) }),
  stackConsole: ({ body }) => ({ lines: [`> ${body.command}`, 'There are 3 of a max of 20 players online: Alex, Sam, Kim'] }),
  createFirewallRule: ({ world, body }) => (world.firewall.rules.push({ id: world.id(), ...body }), (world.firewall.changed = true), { id: world.id() }),
  updateFirewallRule: ({ world, params, body }) => (Object.assign(find(world.firewall.rules, params.id), body), void (world.firewall.changed = true)),
  deleteFirewallRule: ({ world, params }) => (drop(world.firewall.rules, params.id), void (world.firewall.changed = true)),
  listBackupTargets: ({ world }) => world.backupTargets,
  createBackupTarget({ world, body }) {
    const id = world.id();
    world.backupTargets.push({ id, name: body.name, repository: body.repository, kind: body.repository.split(':')[0], signed_out: false, check_days: 0, check_load: false, last_check_at: 0, last_check_ok_at: 0, created_at: world.now() });
    const key = body.repository.startsWith('sftp:') && !body.env?.some((entry: { name: string }) => entry.name === 'SFTP_PASSWORD');
    return { id, password: 'correct-horse-battery-staple-7741', ...(key && { public_key: 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIFhQ2nWbqkOr5YQh9XbqkOr5YQh9XbqkOr5YQh9Xbqk0' }) };
  },
  getSftpHostKey: () => ({ host_key: 'ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEb3Rr0nYH7p3Kq5vJm1sT8wZxL2cU6dNgQ4aFhVeYiP', fingerprint: 'SHA256:p7Jm3vX2kQ9sLwT5nR8cYb4dZ1hF6gUeA0iKoNtVqMx' }),
  getSystem: ({ world }): S['System'] => world.user.role === 'customer' ? {
    // Like the server: nothing about the machine, and of the components only whether the databases are there.
    hostname: '', os: '', kernel: '', panel_version: '', agent_version: '', nginx_version: '', http3: false, docker: false, reboot_required: false, node_versions: [], services: [], php_versions: ['7.4', '8.3', '8.4', '8.5'],
    addresses: ['203.0.113.10', '2001:db8::10'], addresses_source: 'server',
    components: mockComponents(world).filter(({ id }) => ['mariadb', 'postgresql'].includes(id)).map(({ id, installed }) => ({ id, installed, name: '', source: '', cost: '' })),
  } : ({
    hostname: 'web1', os: 'Ubuntu 24.04.4 LTS', kernel: '6.8.0-90-generic', panel_version: '0.1.0', agent_version: '0.1.0', nginx_version: '1.28.1', http3: true, docker: true, reboot_required: true, ...(world.rebootAt && { reboot_at: world.rebootAt }), stacks_to_restart: ['minecraft'], sites_to_restart: [], addresses: ['203.0.113.10', '2001:db8::10'], addresses_source: 'server', frankenphp: frankenVersion(world), php_versions: ['7.4', '8.3', '8.4', '8.5'], node_versions: ['22', '24'],
    suggested_limits: { memory_mb: 2048, cpu_percent: 800, max_children: 32 },
    services: mockServices,
    components: mockComponents(world),
  }),
  getHardware: ({ world }): S['Hardware'] => ({
    os: 'Ubuntu 24.04.4 LTS', kernel: '6.8.0-90-generic', arch: 'x86_64', machine: 'Supermicro X13SAE-F', provider: 'netcup VPS Lite 2 G12s', virtual: catalogOf(world) !== world.catalog, booted_at: world.now() - 41 * 86_400,
    cpu: { model: 'AMD Ryzen 7 7700 8-Core Processor', sockets: 1, cores: 8, threads: 16, max_mhz: 5390, temperature: 52.4 },
    memory: { total: 64_205 * MIB, used: 21_811 * MIB, swap_total: 4096 * MIB, swap_used: 112 * MIB, slots: 4, ecc: true, modules: Array.from({ length: 2 }, () => ({ bytes: 32 * 1024 * MIB, type: 'DDR5', speed: 4800, maker: 'Samsung' })) },
    disks: [{ name: 'md0', model: 'RAID1', type: 'raid', bytes: 953 * 1024 * MIB, raids: [] }, ...['nvme0n1', 'nvme1n1'].map((name, i) => ({ name, model: 'SAMSUNG MZVL21T0HCLR', type: 'nvme' as const, bytes: 954 * 1024 * MIB, raids: ['md0'], temperature: 38 + i })), { name: 'sda', model: 'ST8000NM000A', type: 'hdd', bytes: 7452 * 1024 * MIB, raids: [], temperature: 34 }],
    spaces: [{ path: '/', file_system: 'ext4', disk: 'md0', total: 937 * 1024 * MIB, used: 312 * 1024 * MIB }, { path: '/backup', file_system: 'xfs', disk: 'sda', total: 7448 * 1024 * MIB, used: 5120 * 1024 * MIB }],
    networks: [{ name: 'eno1', up: true, mbps: 10_000 }, { name: 'eno2', up: false, mbps: 0 }],
  }),
  getSoftware: ({ world }): S['Software'] => {
    const program = (id: string, name: string, installed: string, more: Partial<S['Program']> = {}): S['Program'] => ({ id, name, installed, offered: '', security: false, end_of_life: false, ...more });
    return {
      checked_at: world.now() - 2 * 3600,
      programs: [program('panel', 'BulwarkCP', '0.1.0', { offered: '0.2.0' }), program('docker', 'Docker', '29.1.0'), program('git', 'Git', '2.43.0'), program('wp-cli', 'WP-CLI', '2.12.0', { offered: '3.0.1' }), program('ssh', 'OpenSSH', '9.6p1'), program('mariadb', 'MariaDB', '10.11.14'), program('nginx', 'nginx', '1.28.1'), program('node22', 'Node.js 22', '22.20.0', { offered: '22.21.1' }), program('php7.4', 'PHP 7.4', '7.4.33', { end_of_life: true }), program('php8.4', 'PHP 8.4', '8.4.28', { offered: '8.4.29', security: true }), program('postgresql', 'PostgreSQL', '16.11')],
    };
  },
  scheduleReboot({ world, body }) {
    if (body.hostname !== 'web1') throw new MockError(400, 'invalid', 'This is not the name of this server.', 'hostname');
    if (!body.force && world.jobs.some(({ kind, state }) => kind === 'backup.run' && state === 'running')) throw new MockError(409, 'busy', 'This runs right now, and a restart would cut it off: Back up shop. Wait for it, or restart anyway.');
    world.rebootAt = world.now() + (body.hour === undefined ? 60 : 6 * 3600);
    return { at: world.rebootAt };
  },
  cancelReboot: ({ world }) => void (world.rebootAt = 0),
  listBenchmarks: ({ world }) => world.benchmarks,
  runBenchmark: ({ world, body }) => {
    if (!body.disk && !body.network && !body.processor) throw new MockError(422, 'invalid', 'Choose at least one test.', 'disk');
    return startJob(world, 'system.benchmark', 'Run the benchmark', { onDone: () => (world.benchmarks.unshift(benchmark(world.now(), body)), world.emit('system', {}, null)) });
  },
  listPorts: () => [{ port: 22, protocol: 'tcp', address: '0.0.0.0', process: 'sshd' }, { port: 443, protocol: 'tcp', address: '0.0.0.0', process: 'nginx' }, { port: 8443, protocol: 'tcp', address: '127.0.0.1', process: 'bulwarkcp-api' }],
  readAlerts({ world, body }) {
    for (const alert of world.alerts) alert.read ||= body.ids.includes(alert.id);
  },
  getAlertMutes: ({ world }) => world.mutes,
  setAlertMute: ({ world, body }) => void (world.mutes.until = body.hours ? world.now() + body.hours * 3600 : 0),
  setSiteAlertMute: ({ world, params, body }) => {
    const site_id = Number(params.site_id);
    world.mutes.sites = [...world.mutes.sites.filter((one) => one.site_id !== site_id), ...(body.hours ? [{ site_id, until: world.now() + body.hours * 3600 }] : [])];
  },
  getDiskForecast: ({ world }) => (world.alerts.length ? [{ mount: '/', used_percent: 83, days: 12.4 }] : []),
  getDomainExpiry: ({ world }) => ({ enabled: world.domainExpiry, domains: world.domainExpiry ? [{ domain: 'example.com', expires_at: world.now() + 200 * DAY, checked_at: world.now() - 3600 }, { domain: 'example.de', expires_at: 0, checked_at: world.now() - 7200 }] : [] }),
  setDomainExpiry: ({ world, body }) => void (world.domainExpiry = body.enabled),
  getUptimeHistory: ({ world, params }) => {
    const check = find(world.uptime, params.id);
    const outages = check.availability === undefined ? [] : [{ started_at: world.now() - 2 * DAY, ended_at: world.now() - 2 * DAY + 420, reason: 'The site answers with error 502 (Bad Gateway).' }];
    return { since: check.watched_since ?? 0, ...(check.availability !== undefined && { availability: check.availability }), outages };
  },
  listAlerts: ({ world, query }) => world.alerts.filter((a) => query.get('open') !== 'true' || !a.resolved_at),
  listUptime: ({ world, query }) => world.uptime.filter((u) => !query.get('site_id') || u.site_id === Number(query.get('site_id'))),
  createUptime({ world, body }) {
    const id = world.id();
    world.uptime.push({ id, state: 'unknown', last_ms: 0, last_error: '', checked_at: 0, ...body });
    return { id };
  },
  addMissingUptime({ world }) {
    const missing = world.sites.filter(({ id, state }) => !['trashed', 'suspended'].includes(state) && !world.uptime.some((check) => check.site_id === id));
    const skipped = missing.filter(({ config }) => config.domains.every((name) => name.startsWith('*.')));
    const added = missing.filter((site) => !skipped.includes(site));
    for (const { id, config } of added) world.uptime.push({ id: world.id(), url: `https://${config.domains[0]}/`, keyword: '', interval_s: 300, enabled: true, state: 'unknown', last_ms: 0, last_error: '', checked_at: 0, site_id: id });
    return { added: added.map(({ id }) => id), skipped: skipped.map(({ id }) => ({ site_id: id, reason: 'This site has no domain without a wildcard.' })) };
  },
  updateUptime: ({ world, params, body }) => void Object.assign(find(world.uptime, params.id), body),
  deleteUptime: ({ world, params }) => drop(world.uptime, params.id),
  listChannels: ({ world }) => world.channels,
  createChannel({ world, body: { config: _, ...body } }) {
    const id = world.id();
    world.channels.push({ id, last_error: '', ...body });
    return { id };
  },
  updateChannel: ({ world, params, body: { config: _, ...body } }) => void Object.assign(find(world.channels, params.id), body),
  deleteChannel: ({ world, params }) => drop(world.channels, params.id),
  getSettings: ({ world }) => world.settings,
  deleteConversation: ({ world, params }) => drop(world.conversations, params.id),
  listAgents: ({ world }) => world.agents,
  createAgentToken: ({ world }) => ({ id: world.id(), token: 'bcpa_5d1e0b7c9a3f42e8' }),
  pauseAgents: ({ world }) => world.agents.forEach((a) => Object.assign(a, { paused: true, paused_reason: 'Paused by an admin' })),
  resumeAgent: ({ world, params }) => void Object.assign(find(world.agents, params.id), { paused: false, paused_reason: '' }),
  deleteAgent: ({ world, params }) => drop(world.agents, params.id),
  listChangeSets: ({ world, query }) => world.changeSets.filter((c) => !query.get('state') || c.state === query.get('state')),
  getChangeSet: ({ world, params }) => find(world.changeSets, params.id),
  listFeatures: ({ world }): S['Feature'][] => [
    { name: 'databases', title: 'Databases and LDB', summary: 'MariaDB or PostgreSQL for your sites, with LDB as the web tool.', cost: 'About 80 to 150 MB of memory for the database server. LDB runs only while someone uses it.', needs: [] },
    { name: 'docker', title: 'Docker', summary: 'Containers, Compose projects and game servers, each isolated under its own user.', cost: 'About 100 MB of memory per stack for its own Docker daemon, plus the containers.', needs: ['docker'] },
    { name: 'traffic', title: 'Traffic statistics', summary: 'Requests, errors and top pages per site, counted from the server’s logs. No cookies, no stored addresses.', cost: 'A few MB of disk per site.', needs: [] },
    { name: 'terminal', title: 'Site terminal', summary: 'A shell in the browser that runs as the user of one site, never as root. Opening it needs a confirmed identity.', cost: 'About 5 MB of memory while a terminal is open.', needs: [] },
    { name: 'coding', title: 'Coding agents', summary: 'Claude Code, Codex and OpenCode in permanent consoles, each workspace under a user of its own. You install only the ones you want, and sign in with your own account.', cost: 'Nothing until a console is awake, then about 110 to 370 MB of memory for the agent and more for what it starts.', needs: ['tmux'] },
    { name: 'ssh', title: 'SSH access', summary: 'Keys of a site can also open a shell over SSH, as the user of that site.', cost: 'About 5 MB of memory per open connection.', needs: [] },
    { name: 'uptime', title: 'Uptime checks', summary: 'Calls your sites regularly and alerts you when one is down.', cost: 'Almost nothing.', needs: [] },
    { name: 'assistant', title: 'AI assistant', summary: 'Explains logs and errors, drafts configs, proposes changes you approve. Sends the data you ask about to the AI provider you choose. Needs the LLM Module.', cost: 'Almost nothing here; usage is billed by the provider.', needs: [] },
    { name: 'logcheck', title: 'Log check', summary: 'Counts sign-ins, errors and attacks in the logs, compares them with earlier days and warns you. No line of a log is stored or sent.', cost: 'A few seconds of work once a day or every six hours, and a few MB of disk.', needs: [] },
    { name: 'attackmap', title: 'Attack map', summary: 'A world map of the countries from which strangers try to sign in or search your websites for holes, and country flags in the audit log. Counted on this server from its own logs; no address is sent anywhere.', cost: 'Nothing keeps running. A few seconds of work when you open the map, and a few MB of disk.', needs: [] },
    { name: 'cloud', title: 'Cloud storage for backups', summary: 'Google Drive and OneDrive as places for backups, and ZIP files on S3 and Backblaze B2. You need an app of your own at Google or Microsoft.', cost: 'Memory only while a backup runs, and 85 MB of disk space for rclone.', needs: [] },
    { name: 'drives', title: 'Cloud drives in the file manager', summary: 'People connect their own Google Drive or OneDrive and copy files into sites and workspaces. Read-only, and nobody else sees the files. Whoever takes over this server could read connected drives.', cost: 'Memory only while a folder is opened or a file is copied, and 85 MB of disk space for rclone.', needs: ['rclone'] },
    { name: 'errors', title: 'Error overview', summary: 'Collects the errors of PHP, nginx and your apps once an hour, counts equal ones together and warns about new ones. Values, addresses and names in the messages are masked.', cost: 'A few seconds of work every hour, and a few MB of disk.', needs: [] },
    { name: 'diskhealth', title: 'Disk health', summary: 'Reads what the disks report about wear and errors, and warns before one fails.', cost: 'A few seconds of work once a day. Nothing keeps running.', needs: ['smartmontools'] },
    { name: 'mail', title: 'Mail for sites', summary: 'Sites send through your mail provider, without knowing its password.', cost: 'Memory only while a message is sent.', needs: [] },
    { name: 'quota', title: 'Storage limits in the file system', summary: 'The file system stops a site at its limit at once, instead of a count every hour.', cost: 'Almost nothing.', needs: ['quota'] },
    { name: 'vpn', title: 'VPN', summary: 'Phones and computers reach this server from anywhere through a protected connection of WireGuard.', cost: 'Almost nothing: no program runs for it.', needs: ['wireguard-tools'] },
    { name: 'agents', title: 'AI agent access (MCP)', summary: 'Lets external AI agents use a limited set of tools with approvals.', cost: 'Almost nothing.', needs: [] },
  ].filter(({ name }) => name !== 'logcheck' || mayCheckLogs(world)).map((f) => ({ ...f, name: f.name as S['FeatureName'], enabled: world.features.has(f.name as S['FeatureName']) })),
  setFeature({ world, params, body }) {
    const name = params.name as S['FeatureName'];
    return startJob(world, 'feature.set', `Switch ${body.enabled ? 'on' : 'off'} ${name}`, { onDone: () => (body.enabled ? world.features.add(name) : world.features.delete(name)) });
  },
  // Each section keeps its own fixtures; they replace the simple ones above.
  ...siteHandlers,
  ...appHandlers,
  ...dailySiteHandlers,
  ...databaseHandlers,
  ...certificateHandlers,
  ...backupHandlers,
  ...firewallHandlers,
  ...dockerHandlers,
  ...moduleHandlers,
  ...adminHandlers,
  ...panelUpdateHandlers,
  ...assistantHandlers,
  ...aiHandlers,
  ...logCheckHandlers,
  ...attackHandlers,
  ...historyHandlers,
  ...terminalHandlers,
  ...codingHandlers,
  ...boardHandlers,
  ...careHandlers,
  ...dailyServerHandlers,
  ...driveHandlers,
  ...vpnHandlers,
};
