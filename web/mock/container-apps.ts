import type { components } from '../src/lib/api/schema.d.ts';
import { find, MockError, startJob, type Call, type Handler } from './handlers.ts';
import { DAY, MIB, perWorld } from './shared.ts';
import { siteConfig, type World } from './world.ts';

type S = components['schemas'];
type Kept = { config: S['AppConfig']; env: string[]; password: boolean; state: S['App']['state']; release: number; releases: S['AppRelease'][]; lastError: string; stackId: number; git: S['GitDeploy'] };

const digest = (seed: string) => `sha256:${Array.from({ length: 64 }, (_, i) => ((seed.charCodeAt(i % seed.length) * (i + 7)) % 16).toString(16)).join('')}`;
const configOf = (more: Partial<S['AppConfig']>): S['AppConfig'] => ({
  source: 'image', image: '', registry_user: '', folder: '', dockerfile: '', package: '', port: 8080, health_path: '/health', commands: { start: [], migrate: [], backup: [], restore: [] }, volumes: [],
  limits: { memory_mb: 512, cpu_percent: 100, tasks: 256 }, build: { minutes: 15, memory_mb: 2048 }, database: false, read_only: true, upload_mb: 64, streaming: false, ...more,
});
const gitOf = (id: number, repository = '', ref = ''): S['GitDeploy'] => ({
  repository, ref, build: [], shared: [], keep: 5, last_commit: '', last_deploy_at: 0, deploy_key: repository && `ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample app${id}`, webhook_url: repository && `https://panel.example.com/api/hooks/${id}`,
  webhook_secret_set: false, releases: [], current: '', available_steps: [],
});
const { get: appsOf } = perWorld(() => new Map<number, Kept>());
const { get: broken } = perWorld(() => ({ next: false }));

function release(number: number, at: number, state: S['AppRelease']['state'], more: Partial<S['AppRelease']> = {}): S['AppRelease'] {
  return { number, state, image: '', digest: '', image_id: digest(`image${number}`), commit: '', size: 18 * MIB, has_dump: false, error: '', actor: 'owner@example.com', created_at: at, live_at: state === 'failed' ? 0 : at + 40, ...more };
}

/** Like the server: an app is a stack and a proxy site. */
function addParts(world: World, siteId: number, stackId: number, name: string, domains: string[], config: S['AppConfig'], state: 'pending' | 'active') {
  world.sites.push({
    id: siteId, name, config: siteConfig(domains[0]!, { kind: 'proxy', domains, redirect_domains: [], docroot: '', php_version: '', port: 20_000 + siteId, front_controller: false, redirects: [] }), app: '', container_app: true,
    state, last_error: '', disk_bytes: 0, created_at: world.now() - (state === 'active' ? 30 * DAY : 0), trashed_at: 0,
  });
  world.stacks.push({ id: stackId, name, recipe: '', state, last_error: '', limits: config.limits, ports: [{ port: 20_000 + siteId, container_port: config.port, protocol: 'tcp', open: false, http: true }], created_at: world.now(), compose: 'services: {}\n', containers: [], memory: 0, console: false, env: [], volumes: config.volumes.map((volume) => volume.name), restart_needed: false });
}
export function addApps(world: World, kind: 'ready' | 'broken' | 'unplanned'): void {
  const ago = (days: number) => world.now() - Math.round(days * DAY);
  const orders = configOf({ source: 'git', package: './cmd/orders', database: true, volumes: [{ name: 'uploads', path: '/data/uploads' }], commands: { start: [], migrate: ['/app', 'migrate', 'up'], backup: [], restore: [] }, streaming: true });
  const links = configOf({ image: 'ghcr.io/example/links:2.3.1', registry_user: 'example-bot', limits: { memory_mb: 128, cpu_percent: 50, tasks: 64 } });
  const build = (number: number, days: number, state: S['AppRelease']['state'], commit: string, more: Partial<S['AppRelease']> = {}) => release(number, ago(days), state, { commit, image: `bulwarkcp/orders:r${number}`, ...more });
  appsOf(world).set(9, {
    config: orders, env: ['MAIL_TOKEN', 'PUBLIC_URL'], password: false, state: 'active', release: 7, lastError: '', stackId: 3, git: gitOf(9, 'git@github.com:example/orders.git', 'main'),
    releases: [
      build(7, 0.4, 'live', '8c1f04ae5b7d2e9360f1c4a8b2d7e6f5091a3c4b'), build(6, 2, 'failed', '51d0be7726a1f0c9e8d3b4a5768990ab12cd34ef', { actor: 'webhook', error: 'The migration ended with code 1: column "customer_id" of relation "orders" already exists' }),
      build(5, 6, 'ready', 'e07a9d3312bc45de67f8901234ab56cd78ef9012', { has_dump: true }), build(4, 13, 'ready', '2b94c6f0a1d2e3f405162738495a6b7c8d9e0f1a', { actor: 'webhook' }),
    ],
  });
  addParts(world, 9, 3, 'orders', ['orders.example.com'], orders, 'active');
  appsOf(world).set(10, {
    config: links, env: ['BASE_URL'], password: true, state: 'active', release: 3, lastError: '', stackId: 4, git: gitOf(10),
    releases: [release(3, ago(3), 'live', { image: links.image, digest: digest('links3'), size: 9 * MIB }), release(2, ago(21), 'ready', { image: 'ghcr.io/example/links:2.3.0', digest: digest('links2'), size: 9 * MIB })],
  });
  addParts(world, 10, 4, 'links', ['go.example.com'], links, 'active');
  if (kind !== 'unplanned') world.modules.plans.set(3, { target_id: 1, hour: 2, keep_daily: 7, keep_weekly: 4, keep_monthly: 6, stop: true, enabled: true, last_run_at: ago(0.2), last_ok_at: ago(0.2), stored_bytes: 340 * MIB });
  broken(world).next = kind === 'broken';
}

const isAdmin = ({ user }: World) => user.role === 'owner' || user.role === 'admin';
function kept({ world, params }: Call): Kept {
  const app = appsOf(world).get(find(world.sites, params.site_id).id);
  if (!app) throw new MockError(404, 'not_found', 'Not found.');
  return app;
}
function appOf(world: World, siteId: number, { config, releases, release: number, state, lastError, stackId }: Kept): S['App'] {
  const site = find(world.sites, siteId);
  const live = releases.find((one) => one.number === number);
  return { site_id: siteId, stack_id: stackId, name: site.name, domain: site.config.domains[0]!, source: config.source, version: live?.commit.slice(0, 8) || /:([\w.-]+)$/.exec(live?.image.split('@')[0] ?? '')?.[1] || '', state, release: number, ...(lastError && { last_error: lastError }) };
}
const containersOf = (name: string, { config, state, release: number }: Kept): S['Container'][] => {
  const one = (service: string, image: string): S['Container'] => ({ id: `${name}-${service}`, name: `${name}-${service}-1`, image, state: 'running', status: 'Up 9 hours' });
  return state === 'stopped' || !number ? [] : [one('app', `bulwarkcp/${name}:r${number}`), ...(config.database ? [one('database', 'postgres:18-alpine')] : [])];
};
/** The containers of the stack of an app; nothing for other stacks. */
export function appStack(world: World, stackId: number): Partial<S['Stack']> {
  const app = [...appsOf(world).values()].find((one) => one.stackId === stackId);
  if (!app) return {};
  const containers = containersOf(find(world.stacks, stackId).name, app);
  return { containers, state: app.state === 'stopped' ? 'stopped' : 'active', memory: containers.length ? Math.round(app.config.limits.memory_mb * 0.31) * MIB : 0 };
}
const pausesOf = ({ volumes, commands }: S['AppConfig']) => volumes.length > 0 || commands.migrate.length > 0;

function announce(world: World, siteId: number, stackId: number) {
  world.emit('site', { id: siteId }, siteId);
  world.emit('stack', { id: stackId });
}
/** A new release that takes over, or fails and leaves the old one in place. */
function newRelease(call: Call, title: string, kind = 'app.update') {
  const { world } = call;
  const siteId = Number(call.params.site_id);
  const app = kept(call);
  if (app.state === 'working') throw new MockError(409, 'busy', 'A change of this app is still running.');
  const before = app.state;
  const { source, image } = app.config;
  const number = Math.max(0, ...app.releases.map((one) => one.number)) + 1;
  const next = release(number, world.now(), 'working', { image: source === 'git' ? `bulwarkcp/app:r${number}` : image, live_at: 0, size: 0, image_id: '', actor: world.user.email });
  app.releases.unshift(next);
  app.state = 'working';
  const error = source === 'git' && !app.release ? 'Your Git host refused the deploy key: Permission denied (publickey).' : 'The health check of the new version got no answer within 60 seconds. The version from before runs again.';
  const fails = broken(world).next ? error : undefined;
  broken(world).next = false;
  const done = (rest: Partial<S['AppRelease']>) => (Object.assign(next, { image_id: digest(`image${number}`), size: 18 * MIB, ...(source === 'git' ? { commit: `a90c7de${number}4be1f0c5d6e7f8091a2b3c4d5e6f7a8` } : { digest: digest(`digest${number}`) }) }, rest), announce(world, siteId, app.stackId));
  return startJob(world, kind, title, {
    siteId, stackId: app.stackId, fails,
    onFail: () => (Object.assign(app, { state: before, lastError: error }), done({ state: 'failed', error })),
    onDone() {
      for (const one of app.releases) if (one.state === 'live') Object.assign(one, { state: 'ready', has_dump: app.config.database && app.config.commands.migrate.length > 0 });
      Object.assign(app, { state: 'active', release: number, lastError: '' });
      Object.assign(find(world.sites, siteId), { state: 'active' });
      Object.assign(find(world.stacks, app.stackId), { state: 'active' });
      done({ state: 'live', live_at: world.now() });
    },
  });
}

export const appHandlers = {
  listApps: ({ world }) => [...appsOf(world)].map(([id, app]) => appOf(world, id, app)),
  getApp(call): S['AppDetails'] {
    const { world } = call;
    const app = kept(call);
    const own = appOf(world, Number(call.params.site_id), app);
    const { config } = app;
    const running = app.state !== 'stopped' && app.release > 0;
    return {
      app: own, releases: app.releases, containers: containersOf(own.name, app), pauses: pausesOf(config), ...(running && { memory: Math.round(config.limits.memory_mb * 0.31) * MIB, healthy: app.state !== 'failed' }),
      // Like the server: what decides about the app is for admins.
      ...(isAdmin(world)
        ? { config, env: app.env, registry_password_set: app.password, deletes: [`Site ${own.domain}`, ...(config.database ? ['PostgreSQL database with all data'] : []), ...config.volumes.map(({ name, path }) => `Volume ${name} (${path})`), `${app.releases.length} releases with their images`, 'Variables and secrets'] }
        : { config: configOf({ source: config.source, port: config.port, health_path: config.health_path, limits: config.limits }), env: [], registry_password_set: false, deletes: [] }),
    };
  },
  createApp({ world, body }): S['AppRef'] {
    if (world.sites.some((one) => one.name === body.name)) throw new MockError(422, 'invalid', 'A site with this name exists already.', 'name');
    if (world.sites.some((one) => one.config.domains.some((domain) => body.domains.includes(domain)))) throw new MockError(422, 'invalid', 'Another site uses this domain.', 'domains');
    if (body.config.image.startsWith('localhost')) throw new MockError(422, 'invalid', 'Use an image of a registry on the internet.', 'config.image');
    const [siteId, stackId] = [world.id(), world.id()];
    addParts(world, siteId, stackId, body.name, body.domains, body.config, 'pending');
    appsOf(world).set(siteId, { config: body.config, env: body.env.map(({ name }: S['EnvInput']) => name), password: Boolean(body.registry_password), state: 'new', release: 0, releases: [], lastError: '', stackId, git: gitOf(siteId, body.repository, body.ref) });
    if (body.start === false) {
      const ready = () => (Object.assign(find(world.sites, siteId), { state: 'active' }), Object.assign(find(world.stacks, stackId), { state: 'active' }), announce(world, siteId, stackId));
      return { job_id: startJob(world, 'app.setup', `Create app ${body.name}`, { siteId, stackId, onDone: ready }).job_id, site_id: siteId };
    }
    const { job_id } = newRelease({ world, params: { site_id: String(siteId) }, query: new URLSearchParams(), body }, `Create app ${body.name}`, 'app.create');
    return { job_id, site_id: siteId };
  },
  updateApp(call) {
    const app = kept(call);
    const { config, env, registry_password, delete_database } = call.body as S['AppInput'];
    if (app.config.database && !config.database && !delete_database) throw new MockError(409, 'conflict', 'Confirm that the database is deleted.');
    Object.assign(app, { config, env: env.map(({ name }) => name), password: app.password || Boolean(registry_password) });
    return newRelease(call, `Change the settings of ${find(call.world.sites, call.params.site_id).name}`, config.source === 'git' ? 'app.source' : 'app.settings');
  },
  updateAppRelease: (call) => newRelease(call, `Update ${find(call.world.sites, call.params.site_id).name}${call.body?.fresh ? ' from scratch' : ''}`),
  controlApp(call) {
    const { world, params, body } = call;
    const app = kept(call);
    const id = Number(params.site_id);
    return startJob(world, 'app.control', `${{ start: 'Start', stop: 'Stop', restart: 'Restart' }[body.action as 'start']} ${find(world.sites, id).name}`, { siteId: id, stackId: app.stackId, onDone: () => ((app.state = body.action === 'stop' ? 'stopped' : 'active'), announce(world, id, app.stackId)) });
  },
  activateAppRelease(call) {
    const { world, params, body } = call;
    const app = kept(call);
    const id = Number(params.site_id);
    const wanted = app.releases.find(({ number }) => number === Number(params.number));
    if (wanted?.state !== 'ready') throw new MockError(409, 'conflict', 'This release is not on the server any more.');
    if (body.load_dump && !isAdmin(world)) throw new MockError(403, 'forbidden', 'You are not allowed to do this.');
    if (body.load_dump && !wanted.has_dump) throw new MockError(409, 'conflict', 'This release has no copy of its database.');
    app.state = 'working';
    return startJob(world, 'app.activate', `Go back to release ${wanted.number} of ${find(world.sites, id).name}`, { siteId: id, stackId: app.stackId, onDone() {
      for (const one of app.releases) if (one.state === 'live') one.state = 'ready';
      Object.assign(wanted, { state: 'live', live_at: world.now(), ...(body.load_dump && { has_dump: false }) });
      Object.assign(app, { state: 'active', release: wanted.number, lastError: '' });
      announce(world, id, app.stackId);
    } });
  },
  deleteAppRelease({ world, params }) {
    const id = find(world.sites, params.site_id).id;
    const app = kept({ world, params, query: new URLSearchParams(), body: undefined });
    const unwanted = app.releases.find(({ number }) => number === Number(params.number));
    if (!unwanted) throw new MockError(404, 'not_found', 'Not found.');
    if (unwanted.number === app.release) throw new MockError(409, 'conflict', 'This release runs. Go to another one first.');
    return startJob(world, 'app.forget', `Delete release ${unwanted.number} of ${find(world.sites, id).name}`, { siteId: id, stackId: app.stackId, onDone: () => (app.releases.splice(app.releases.indexOf(unwanted), 1), announce(world, id, app.stackId)) });
  },
  getAppLogs({ query }): S['LogLines'] {
    const search = (query.get('search') ?? '').toLowerCase();
    const database = query.get('service') === 'database';
    const lines = Array.from({ length: Math.min(Number(query.get('lines') ?? 200), 2000) }, (_, i) => database
      ? `2026-12-27 07:${String(i % 60).padStart(2, '0')}:11 UTC [${40 + i}] LOG:  checkpoint complete: wrote ${i % 90} buffers`
      : `{"time":"2026-12-27T07:${String(i % 60).padStart(2, '0')}:07Z","level":"${i % 25 === 9 ? 'ERROR' : 'INFO'}","msg":"${i % 25 === 9 ? 'payment provider timed out' : 'request'}","path":"/orders/${1000 + i}","ms":${3 + (i % 40)}}`);
    return { lines: lines.filter((line) => line.toLowerCase().includes(search)) };
  },
  deleteApp(call) {
    const { world, params, query } = call;
    const app = kept(call);
    const site = find(world.sites, params.site_id);
    if (query.get('backup') === 'true' && !world.modules.plans.has(app.stackId)) throw new MockError(409, 'no_backup_plan', 'Make a backup plan for this stack first.');
    return startJob(world, 'app.delete', `Delete ${site.name}`, { siteId: site.id, onDone() {
      appsOf(world).delete(site.id);
      world.sites.splice(world.sites.indexOf(site), 1);
      world.stacks.splice(world.stacks.indexOf(find(world.stacks, app.stackId)), 1);
      announce(world, site.id, app.stackId);
    } });
  },
} satisfies Record<string, Handler>;

/** The Git access of a site with an app, empty for people who aren't admins, as on the server; undefined for other sites. */
export function appGit(call: Call): S['GitDeploy'] | undefined {
  const app = appsOf(call.world).get(Number(call.params.site_id));
  return app && !isAdmin(call.world) ? gitOf(Number(call.params.site_id)) : app?.git;
}
