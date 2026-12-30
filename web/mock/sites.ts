import type { components } from '../src/lib/api/schema.d.ts';
import { appGit } from './container-apps.ts';
import { find, MockError, startJob, type Call, type Handler } from './handlers.ts';
import { DAY, MIB } from './shared.ts';
import type { World } from './world.ts';

type S = components['schemas'];
type Node = { dir: boolean; link: boolean; text: string; size: number; mode: string; modified: number };
/** 48 × 32 pixels; every photo but the second, which is broken. */
const PHOTO = Buffer.from('iVBORw0KGgoAAAANSUhEUgAAADAAAAAgCAIAAADbtmxLAAAAOklEQVR42u3OMQ0AIAwAsAnj5kYT9zShbRr4tqRJBTT2fa2EkJCQkJCQkJCQ0LDQytOKkJCQkJDQpwLvgSz5b41mvQAAAABJRU5ErkJggg==', 'base64');
const BUILD_STEPS = ['artisan-migrate', 'artisan-optimize', 'asset-map-compile', 'composer-install', 'django-migrate', 'django-static', 'doctrine-migrate', 'npm-build', 'npm-ci', 'symfony-cache', 'typo3-setup'];

/** What belongs to one site. Every site starts with the same content, except where a state has to be shown. */
function newParts(world: World, { id, name, config }: S['Site']) {
  const now = world.now();
  const files = new Map<string, Node>();
  const add = (path: string, text = '', more: Partial<Node> = {}) => files.set(path, { dir: false, link: false, text, size: text.length, mode: '0644', modified: now - ((path.length * 7919) % 900_000), ...more });
  // Sites that the wizard made are as empty as on the server.
  if (id > 1000) {
    if (config.docroot === '.') add('index.php'); // WordPress
    else if (config.docroot) add(config.docroot, '', { dir: true, size: 4096, mode: '0755' });
  } else fillSite(add);
  return {
    files,
    env: ['APP_ENV', 'DATABASE_URL', 'MAILER_DSN'],
    trash: [] as (S['TrashedFile'] & { nodes: [string, Node][] })[],
    keys: [{ id: 1, name: 'Dana’s laptop', fingerprint: 'SHA256:7uJ0V1xq9mJpQe5bZr3kHn8sWc2yTf6gAa4dLi0oUvE', created_at: now - 20 * DAY, shell: false, commands: false }] as S['SshKey'][],
    git: (id === 1
      ? { repository: 'git@github.com:example/shop.git', ref: 'main', build: ['composer-install', 'npm-ci', 'npm-build'], shared: ['.env', 'public/uploads'], keep: 5, last_commit: '4be1f0c Fix the cart total', last_deploy_at: now - 9000, deploy_key: `ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample ${name}`, webhook_url: `https://panel.example.com/api/hooks/${id}`, webhook_secret_set: true, releases: ['20261220090112', '20261223141500'], current: '20261223141500', versions: [{ release: '20261223141500', commit: '4be1f0c8a2b9d7e6f5a4c3b2a1908f7e6d5c4b3a', subject: 'Fix the cart total', author: 'Dana Developer' }], check_path: '/', previews: { enabled: true, domain: 'preview.shop.example.com', keep_days: 14, databases: true, max: 5 }, available_steps: BUILD_STEPS }
      : { repository: '', ref: '', build: [], shared: [], keep: 5, last_commit: '', last_deploy_at: 0, deploy_key: '', webhook_url: '', webhook_secret_set: false, releases: [], current: '', available_steps: BUILD_STEPS }) as S['GitDeploy'],
    cron: (id === 1
      ? [
          { id: 1, name: 'Queue', schedule: '*:0/5', command: ['php', 'bin/console', 'messenger:consume', '--time-limit=240'], timeout_s: 300, enabled: true, last_run: new Date((now - 200) * 1000).toISOString(), next_run: new Date((now + 100) * 1000).toISOString(), result: 'success', exit_code: 0 },
          { id: 2, name: 'Nightly report', schedule: '*-*-* 03:00:00', command: ['php', 'bin/console', 'app:report'], timeout_s: 3600, enabled: true, last_run: new Date((now - 40_000) * 1000).toISOString(), next_run: new Date((now + 46_000) * 1000).toISOString(), result: 'exit-code', exit_code: 255 },
          { id: 3, name: 'Move the pictures', schedule: '', once_at: now - 7200, command: ['php', 'bin/console', 'app:move'], timeout_s: 3600, enabled: true, last_run: new Date((now - 7199) * 1000).toISOString(), result: 'success', exit_code: 0 },
        ]
      : []) as S['CronJob'][],
  };
}
export type FileTree = Pick<Parts, 'files' | 'trash'>;
export function newTree(world: World, folders: string[], texts: Record<string, string>): FileTree {
  const node = { link: false, modified: world.now() - 900 };
  return {
    files: new Map<string, Node>([
      ...folders.map((path): [string, Node] => [path, { ...node, dir: true, text: '', size: 4096, mode: '0755' }]),
      ...Object.entries(texts).map(([path, text]): [string, Node] => [path, { ...node, dir: false, text, size: text.length, mode: '0644' }]),
    ]),
    trash: [],
  };
}
function fillSite(add: (path: string, text?: string, more?: Partial<Node>) => void) {
  for (const dir of ['config', 'public', 'public/images', 'public/uploads', 'src', 'src/Controller', 'var', 'vendor']) add(dir, '', { dir: true, size: 4096, mode: '0755' });
  add('.env', 'APP_ENV=prod\n', { mode: '0600' });
  add('composer.json', '{\n    "name": "example/shop",\n    "require": {\n        "php": ">=8.4"\n    }\n}\n');
  add('README.md', '# Shop\n\nThe online shop.\n');
  add('config/services.yaml', 'services:\n    _defaults:\n        autowire: true\n');
  add('public/index.php', "<?php\n\ndeclare(strict_types=1);\n\nrequire __DIR__ . '/../vendor/autoload.php';\n\nuse App\\Kernel;\n\n(new Kernel('prod'))->run();\n");
  add('public/theme.zip', '', { size: 3 * MIB });
  add('public/storage', '', { link: true, size: 14 });
  add('src/Kernel.php', '<?php\n\nnamespace App;\n\nfinal class Kernel\n{\n}\n');
  add('var/cache', '', { dir: true, size: 4096, mode: '0755' });
  for (let i = 1; i <= 5000; i++) add(`var/cache/entry-${String(i).padStart(4, '0')}.php`, '', { size: 900 + i });
  add('var/error.log', '', { mode: '0666', size: 48_211 });
  for (let i = 1; i <= 1200; i++) add(`public/images/photo-${String(i).padStart(4, '0')}.jpg`, '', { size: 40_000 + ((i * 7919) % 900_000) });
}
type Parts = ReturnType<typeof newParts>;
const parts = new WeakMap<S['Site'], Parts>();

const siteOf = ({ world, params }: Call) => find(world.sites, params.site_id);
export function partsOf(call: Call): Parts {
  // A workspace brings its own tree; the file handlers need nothing else.
  if (call.tree) return call.tree as Parts;
  const site = siteOf(call);
  return parts.get(site) ?? parts.set(site, newParts(call.world, site)).get(site)!;
}
function cacheState({ state, config }: S['Site']): S['Site']['page_cache_state'] {
  if (!config.page_cache?.enabled) return undefined;
  if (state === 'suspended' || config.maintenance) return 'offline';
  if (config.basic_auth_users.length) return 'password';
  if (config.allow_ips.length || config.deny_ips.length) return 'ip_list';
  return /\$http_|allow |deny /.test(config.snippet) ? 'snippet' : 'on';
}
/** A job of the site; `done` changes the fixtures when it is over. */
function job(call: Call, kind: string, title: string, done?: () => void) {
  if (call.tree) return startJob(call.world, kind, title, { ...(done && { onDone: done }) });
  const site = siteOf(call);
  return startJob(call.world, kind, title, { siteId: site.id, onDone: () => (done?.(), call.world.emit('site', { id: site.id }, site.id)) });
}
const setState = (call: Call, kind: string, title: string, state: S['Site']['state'], more: Partial<S['Site']> = {}) => {
  const site = siteOf(call);
  return job(call, kind, `${title} ${site.config.domains[0]}`, () => Object.assign(site, { state, ...more }));
};
const invalid = (message: string, field: string) => new MockError(422, 'invalid', message, field);
const conflict = (message: string) => new MockError(409, 'conflict', message);

const clean = (path: string | null) => (path ?? '').replace(/^\.?\/|^\.$|\/$/g, '');
function nodeOf(files: Parts['files'], path: string | null): Node {
  const node = files.get(clean(path));
  if (!node) throw new MockError(404, 'not_found', 'This file does not exist.');
  return node;
}
const etagOf = ({ text, modified }: Node) => `${modified}-${text.length}-${[...text].reduce((sum, char) => (sum * 31 + char.charCodeAt(0)) >>> 0, 7)}`;
const inFolder = (path: string, folder: string) => (folder ? path.startsWith(`${folder}/`) : true) && !path.slice(folder ? folder.length + 1 : 0).includes('/');
const below = (files: Parts['files'], path: string) => [...files.keys()].filter((one) => one === path || one.startsWith(`${path}/`));

function put(call: Call, path: string, text: string, size = text.length) {
  const { files } = partsOf(call);
  const folder = path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : '';
  if (folder && !files.get(folder)?.dir) throw new MockError(404, 'not_found', 'The folder does not exist.');
  const node: Node = { dir: false, link: false, mode: files.get(path)?.mode ?? '0644', text, size, modified: call.world.now() };
  files.set(path, node);
  return node;
}
const accessLog = (n: number) => Array.from({ length: n }, (_, i) => `198.51.100.0 - [24/Dec/2026:01:${String(i % 60).padStart(2, '0')}:07 +0100] "GET /${['', 'cart', 'assets/app.css', 'wp-login.php'][i % 4]} HTTP/2.0" ${i % 4 === 3 ? 404 : 200} ${800 + ((i * 37) % 9000)}`);
const nginx = ({ config }: S['Site'], next = config) => `server {\n    listen 443 ssl;\n    http2 on;\n    server_name ${next.domains.join(' ')};\n    root /srv/sites/app/${next.docroot};\n${next.maintenance ? '    include maintenance.conf;\n' : ''}${next.rate_limit_rps ? `    limit_req zone=visitors rate=${next.rate_limit_rps}r/s;\n` : ''}\n    location / {\n        try_files $uri $uri/ /index.php$is_args$args;\n    }\n${next.snippet ? `\n    # own rules\n${next.snippet.replace(/^/gm, '    ')}\n` : ''}}\n`;

/** What restoring into a copy folder leaves: the tree of the site's home, so its files are below app/. */
export function unpackCopy(world: World, siteId: string, folder: string) {
  const { files } = partsOf({ world, params: { site_id: siteId } } as unknown as Call);
  const add = (path: string, node: Partial<Node>) => files.set(path, { dir: true, link: false, text: '', size: 4096, mode: '0755', modified: world.now(), ...node });
  for (const dir of ['', '/app', '/app/public', '/backups']) add(folder + dir, {});
  add(`${folder}/app/public/index.php`, { dir: false, text: '<?php // from the backup\n', size: 25, mode: '0644' });
  add(`${folder}/app/public/lost.css`, { dir: false, text: 'body{}\n', size: 7, mode: '0644' });
  add(`${folder}/backups/shop-20261220-030000.sql.gz`, { dir: false, size: 40 * 1024 ** 2, mode: '0600' });
}

const marksOf = (world: World, key: string) => (world.marks[key] ??= { note: '', tags: [] });
const notesOf = (world: World, key: string) => ({ note: marksOf(world, key).note, tags: marksOf(world, key).tags });
function setNotes(world: World, key: string, body: S['Notes']) {
  Object.assign(marksOf(world, key), { note: body.note.trim(), tags: [...body.tags].sort() });
  return notesOf(world, key);
}

export const siteHandlers = {
  getSiteNotes: ({ world, params }) => notesOf(world, `site:${params.site_id}`),
  setSiteNotes: ({ world, params, body }) => setNotes(world, `site:${params.site_id}`, body),
  setSiteFavourite: ({ world, params, body }) => void (marksOf(world, `site:${params.site_id}`).favourite = body.favourite),
  getStackNotes: ({ world, params }) => notesOf(world, `stack:${params.id}`),
  setStackNotes: ({ world, params, body }) => setNotes(world, `stack:${params.id}`, body),
  setStackFavourite: ({ world, params, body }) => void (marksOf(world, `stack:${params.id}`).favourite = body.favourite),
  runSiteAction({ world, body }) {
    const jobs: S['JobRef'][] = [];
    const skipped: S['SkippedSite'][] = [];
    for (const id of body.site_ids as number[]) {
      const site = find(world.sites, id);
      const on = body.action === 'maintenance_on';
      const reason = body.action === 'restart' ? (site.state === 'suspended' ? 'This site is suspended. Resume it first.' : ['php', 'app'].includes(site.config.kind) ? '' : 'This site has no PHP or app to restart.')
        
        : body.action === 'update_wordpress' ? (site.app === 'wordpress' ? '' : 'This site has no WordPress that the panel knows of.') : body.action === 'backup' ? '' : !!site.config.maintenance === on ? (on ? 'This site is in maintenance mode already.' : 'This site is not in maintenance mode.') : '';
      if (reason) skipped.push({ site_id: id, reason });
      else jobs.push(startJob(world, body.action === 'restart' ? 'site.restart' : body.action === 'backup' ? 'backup.run' : body.action === 'update_wordpress' ? 'site.wordpress_updates' : 'site.apply', `${body.action} ${site.name}`, { siteId: id, onDone: () => (body.action.startsWith('maintenance') && (site.config.maintenance = on), world.emit('site', { id }, id)) }));
    }
    return { jobs, skipped };
  },
  changePhpVersion({ world, body }) {
    const jobs: S['JobRef'][] = [];
    const skipped: S['SkippedSite'][] = [];
    for (const id of body.site_ids as number[]) {
      const site = find(world.sites, id);
      const { config } = site;
      const reason = config.kind !== 'php' ? "This site doesn't run PHP." : config.php_version === body.version ? `This site uses PHP ${body.version} already.` : '';
      if (reason) skipped.push({ site_id: id, reason });
      else jobs.push(startJob(world, 'site.apply', `Change PHP of ${site.name}`, { siteId: id, onDone: () => (Object.assign(config, { php_version: body.version }), world.emit('site', { id }, id)) }));
    }
    return { jobs, skipped };
  },
  getSite(call) {
    const site = siteOf(call);
    const page_cache_state = cacheState(site);
    return { ...site, ...(page_cache_state && { page_cache_state }) };
  },
  clearPageCache(call) {
    if (!siteOf(call).config.page_cache?.enabled) throw conflict('This site has no page cache.');
  },
  updateSite(call) {
    const site = siteOf(call);
    if (/proxy_pass/.test(call.body.config.snippet)) throw invalid('proxy_pass is not allowed here.', 'snippet');
    if (call.world.sites.some((one) => one !== site && one.config.domains.some((domain) => call.body.config.domains.includes(domain)))) throw invalid('Another site uses this domain.', 'domains');
    if (!!call.body.config.mail !== !!site.config.mail && !['admin', 'owner'].includes(call.world.user.role)) throw new MockError(403, 'forbidden', 'Only an administrator can decide whether a site sends mail.');
    site.config = { ...call.body.config, basic_auth_users: site.config.basic_auth_users };
    return job(call, 'site.apply', `Apply the settings of ${site.name}`);
  },
  previewSite(call) {
    const site = siteOf(call);
    const pool = (config: S['SiteConfig']) => `[${site.name}]\npm = ondemand\npm.max_children = ${config.php.max_children}\nphp_admin_value[memory_limit] = ${config.php.memory_mb}M\n`;
    return { files: [{ path: `/etc/nginx/bulwarkcp/sites/${site.name}.conf`, current: nginx(site), next: nginx(site, call.body.config) }, { path: `/etc/php/8.4/fpm/bulwarkcp/${site.name}.conf`, current: pool(site.config), next: pool(call.body.config) }] };
  },
  setBasicAuth(call) {
    const { config } = siteOf(call);
    config.basic_auth_users = [...new Set([...config.basic_auth_users, call.body.user as string])];
    return job(call, 'site.basic_auth', `Save the login ${call.body.user}`);
  },
  deleteBasicAuth(call) {
    const { config } = siteOf(call);
    config.basic_auth_users = config.basic_auth_users.filter((user) => user !== call.query.get('user'));
    return job(call, 'site.basic_auth', `Remove the login ${call.query.get('user')}`);
  },
  restartSite: (call) => job(call, 'site.restart', `Restart ${siteOf(call).config.domains[0]}`),
  scanSite: (call) => job(call, 'site.scan', `Scan ${siteOf(call).config.domains[0]}`),
  installWordPress(call) {
    if (call.body.admin_password.length < 12) throw invalid('Use 12 to 512 characters without line breaks.', 'admin_password');
    return job(call, 'site.wordpress', `Install WordPress on ${siteOf(call).name}`, () => put(call, 'public/wp-config.php', '<?php\n'));
  },
  getWordPress: (call) => call.world.wordpress,
  setWordPressUpdates: (call) => Object.assign(call.world.wordpress, { auto_update: call.body.auto_update }),
  updateWordPress(call) {
    const look = call.body.install === 'none';
    return job(call, 'site.wordpress_updates', `${look ? 'Look for updates of' : 'Update'} WordPress on ${siteOf(call).name}`, () => {
      Object.assign(call.world.wordpress, { checked_at: call.world.now(), ...(!look && { version: '7.1', updates: [] }) });
      call.world.emit('site', { id: siteOf(call).id }, siteOf(call).id);
    });
  },
  installApp: (call) => job(call, 'site.app', `Install ${call.body.app} on ${siteOf(call).name}`),
  suspendSite: (call) => setState(call, 'site.suspend', 'Suspend', 'suspended'),
  resumeSite: (call) => setState(call, 'site.resume', 'Bring online', 'active'),
  trashSite: (call) => setState(call, 'site.trash', 'Move to trash:', 'trashed', { trashed_at: call.world.now() }),
  restoreSite: (call) => setState(call, 'site.restore', 'Restore', 'active', { trashed_at: 0 }),
  purgeSite: (call) => job(call, 'site.purge', `Delete ${siteOf(call).config.domains[0]}`, () => void call.world.sites.splice(call.world.sites.indexOf(siteOf(call)), 1)),
  cloneSite(call) {
    const { world, body } = call;
    const source = siteOf(call);
    if (world.sites.some(({ name }) => name === body.name)) throw invalid('A site with this name exists already.', 'name');
    const copy: S['Site'] = { ...structuredClone(source), id: world.id(), name: body.name, state: 'pending', created_at: world.now(), certificate: undefined, ...(body.staging && { parent_id: source.id }) };
    copy.config = { ...copy.config, domains: [body.domain], redirect_domains: [] };
    world.sites.push(copy);
    return job(call, 'site.clone', `Copy ${source.config.domains[0]}`, () => ((copy.state = 'active'), world.emit('site', { id: copy.id }, copy.id)));
  },
  pushStaging: (call) => job(call, 'site.push', `Push ${siteOf(call).config.domains[0]} to the live site`),
  getSiteUnits(call): S['Unit'][] {
    const { name, state } = siteOf(call);
    const active = state === 'active' ? 'active' : state === 'failed' ? 'failed' : 'inactive';
    return [
      { name: `bulwarkcpsite-${name}.slice`, active, sub: active, installed: true, memory: active === 'active' ? 151 * MIB : 0 },
      { name: `bulwarkcp-site-${name}.service`, active, sub: active === 'active' ? 'running' : 'dead', installed: true, memory: active === 'active' ? 142 * MIB : 0 },
      { name: `bulwarkcp-site-${name}-redis.service`, active, sub: active === 'active' ? 'running' : 'dead', installed: true, memory: active === 'active' ? 9 * MIB : 0 },
    ];
  },
  getSiteLogs({ query }) {
    const [search, status, from, to] = [(query.get('search') ?? '').toLowerCase(), query.get('status'), Number(query.get('from') ?? 0), Number(query.get('to') || Infinity)];
    const lines = Math.min(Number(query.get('lines') ?? 200), 2000);
    if (query.get('log') === 'error') return { lines: ['2026/12/24 01:12:44 [error] 812#812: *97 open() "/srv/sites/shop/app/public/favicon.ico" failed (2: No such file or directory)', '2026/12/24 01:15:02 [warn] 812#812: *104 a client request body is buffered to a temporary file'].filter((line) => line.toLowerCase().includes(search)) };
    if (query.get('log') === 'cron') return { lines: ['Dec 24 03:00:00 Nightly report: started', 'Dec 24 03:00:02 Nightly report: fatal: no connection to the mail server'].filter((line) => line.toLowerCase().includes(search)) };
    return { lines: query.get('log') === 'app' ? [] : accessLog(lines).filter((line) => {
      const [, minute, code] = /:01:(\d\d):07 .*" (\d)\d\d /.exec(line)!;
      const at = Date.UTC(2026, 11, 24, 0, Number(minute), 7) / 1000;
      return line.toLowerCase().includes(search) && (!status || status[0] === code) && at >= from && at <= to;
    }), ...(search === 'archive' && { cut: true }) };
  },

  listEnv: (call) => partsOf(call).env.toSorted().map((name) => ({ name })),
  setEnv(call) {
    const own = partsOf(call);
    own.env = [...new Set([...own.env, call.body.name as string])];
    return job(call, 'site.env', `Save the variable ${call.body.name}`);
  },
  deleteEnv(call) {
    const own = partsOf(call);
    own.env = own.env.filter((name) => name !== call.query.get('name'));
    return job(call, 'site.env', `Delete the variable ${call.query.get('name')}`);
  },
  setEnvBatch(call) {
    const own = partsOf(call);
    own.env = [...new Set([...own.env, ...(call.body.variables as S['EnvInput'][]).map(({ name }) => name)])];
    return job(call, 'site.env', `Save ${call.body.variables.length} variables`);
  },
  listSshKeys: (call) => partsOf(call).keys,
  addSshKey(call) {
    const { name, public_key: key, shell = false, commands = false } = call.body as S['SshKeyInput'];
    if (!/^ssh-ed25519 AAAA/.test(key)) throw invalid('The key cannot be read.', 'public_key');
    if (shell && key.endsWith('taken')) throw invalid('Another site has this key already. A key for a shell belongs to one site only.', 'public_key');
    partsOf(call).keys.push({ id: call.world.id(), name, fingerprint: 'SHA256:q1Zr3kHn8sWc2yTf6gAa4dLi0oUvE7uJ0V1xq9mJpQe', created_at: call.world.now(), shell, commands });
    return job(call, 'site.ssh_keys', `Add the key ${name}`);
  },
  deleteSshKey(call) {
    const own = partsOf(call);
    const key = find(own.keys, call.params.id);
    own.keys = own.keys.filter((one) => one !== key);
    return job(call, 'site.ssh_keys', `Remove the key ${key.name}`);
  },
  getGitDeploy: (call) => appGit(call) ?? partsOf(call).git,
  setGitDeploy(call) {
    const { id, name } = siteOf(call);
    return Object.assign(appGit(call) ?? partsOf(call).git, call.body, { deploy_key: `ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExample ${name}`, webhook_url: `https://panel.example.com/api/hooks/${id}` });
  },
  deleteGitDeploy(call) {
    Object.assign(partsOf(call).git, { repository: '', ref: '', build: [], shared: [], last_commit: '', last_deploy_at: 0 });
  },
  newWebhookSecret: () => ({ secret: 'whsec_9f2c41d07be84a55b3e6' }),
  deploySite(call) {
    const { git } = partsOf(call);
    return job(call, 'site.deploy', `Deploy ${siteOf(call).config.domains[0]}`, () => {
      const release = new Date(call.world.now() * 1000).toISOString().replace(/\D/g, '').slice(0, 14);
      Object.assign(git, { releases: [...git.releases, release], current: release, last_deploy_at: call.world.now(), last_commit: 'a90c7de Newest commit' });
    });
  },
  rollbackSite: (call) => job(call, 'site.rollback', `Go back to ${call.body.release}`, () => (partsOf(call).git.current = call.body.release)),
  listAllCron: (call) => call.world.sites.filter(({ state }) => state !== 'trashed').flatMap((site) => partsOf({ ...call, params: { site_id: String(site.id) } }).cron.map((job) => ({ site_id: site.id, site: site.name, job }))),
  listCron: (call) => partsOf(call).cron,
  createCron: (call) => (partsOf(call).cron.push({ id: call.world.id(), ...call.body }), job(call, 'cron.apply', `Save ${call.body.name}`)),
  updateCron: (call) => (Object.assign(find(partsOf(call).cron, call.params.id), call.body), job(call, 'cron.apply', `Save ${call.body.name}`)),
  deleteCron(call) {
    const own = partsOf(call);
    const cron = find(own.cron, call.params.id);
    own.cron = own.cron.filter((one) => one !== cron);
    return job(call, 'cron.delete', `Delete ${cron.name}`);
  },
  runCron: (call) => job(call, 'cron.run', `Run ${find(partsOf(call).cron, call.params.id).name}`, () => Object.assign(find(partsOf(call).cron, call.params.id), { last_run: new Date().toISOString(), result: 'success', exit_code: 0 })),

  listFiles(call) {
    const { files } = partsOf(call);
    const folder = clean(call.query.get('path'));
    if (folder && !nodeOf(files, folder).dir) throw invalid('This is not a folder.', 'path');
    const entries = [...files].filter(([path]) => inFolder(path, folder)).map(([path, { text: _, ...node }]) => ({ name: path.split('/').at(-1)!, ...node }));
    return { truncated: false, entries: entries.sort((a, b) => Number(b.dir) - Number(a.dir) || a.name.localeCompare(b.name)) };
  },
  readFile(call): S['FileContent'] {
    // The contract test asks without a path.
    const node = nodeOf(partsOf(call).files, call.query.get('path') || (call.tree ? 'shop/README.md' : 'README.md'));
    return { text: node.text, etag: etagOf(node), size: node.size, binary: false };
  },
  writeFile(call): S['Etag'] {
    const path = clean(call.body.path);
    const now = partsOf(call).files.get(path);
    if (call.body.etag && (!now || etagOf(now) !== call.body.etag)) throw conflict('The file changed meanwhile.');
    return { etag: etagOf(put(call, path, call.body.text)) };
  },
  uploadFile(call) {
    const path = clean(call.query.get('path'));
    const offset = Number(call.query.get('offset') ?? 0);
    if (!offset && call.query.get('overwrite') !== 'true' && partsOf(call).files.has(path)) throw new MockError(409, 'exists', 'A file with this name exists already.');
    put(call, path, '', offset + String(call.body).length);
  },
  downloadFile: ({ query }) => (/photo-(?!0002).*\.jpg$/.test(query.get('path') ?? '') ? PHOTO : Buffer.from('mock file\n')),
  makeFolder(call) {
    const { files } = partsOf(call);
    const path = clean(call.body.path);
    if (files.get(path)?.dir === false) throw conflict('Something with this name exists already.');
    // Like the server: parents are created, too, and a folder that exists is fine.
    path.split('/').forEach((_: string, i: number, all: string[]) => {
      const folder = all.slice(0, i + 1).join('/');
      if (!files.has(folder)) files.set(folder, { dir: true, link: false, text: '', size: 4096, mode: '0755', modified: call.world.now() });
    });
  },
  renameFile(call) {
    const { files } = partsOf(call);
    const [from, to] = [clean(call.body.from), clean(call.body.to)];
    nodeOf(files, from);
    if (files.has(to) && !call.body.overwrite) throw conflict('Something with this name exists already.');
    if (files.get(to)?.dir && below(files, to).length > 1) throw conflict('This folder has files in it. Empty it first.');
    if (to.includes('/')) nodeOf(files, to.slice(0, to.lastIndexOf('/')));
    for (const path of below(files, from)) {
      files.set(to + path.slice(from.length), files.get(path)!);
      files.delete(path);
    }
  },
  fetchFile(call) {
    const { url, folder, name, overwrite } = call.body as S['FetchInput'];
    const last = name || decodeURIComponent(new URL(url).pathname.split('/').at(-1)!);
    const path = clean(folder) ? `${clean(folder)}/${last}` : last;
    if (/localhost|\/\/(10|127|192\.168)\./.test(url)) throw invalid('This address is not on the internet.', 'url');
    if (partsOf(call).files.has(path) && !overwrite) throw new MockError(409, 'exists', 'A file with this name exists already.');
    return job(call, 'files.fetch', `Load ${last}`, () => void put(call, path, '', 5 * MIB));
  },
  deleteFile(call) {
    const { files } = partsOf(call);
    nodeOf(files, call.body.path);
    for (const path of below(files, clean(call.body.path))) files.delete(path);
  },
  moveFiles(call) {
    const { files } = partsOf(call);
    const { folder, names, to } = call.body as S['MoveFilesInput'];
    if (clean(to) && !nodeOf(files, to).dir) throw invalid('This is not a folder.', 'to');
    return { results: names.map((name) => {
      const from = [clean(folder), name].filter(Boolean).join('/');
      const target = [clean(to), name].filter(Boolean).join('/');
      if (!files.has(from)) return { name, error: 'This file does not exist.' };
      if (files.has(target)) return { name, error: `${target} exists already` };
      if (`${target}/`.startsWith(`${from}/`)) return { name, error: 'a folder cannot be moved into itself' };
      for (const path of below(files, from)) {
        files.set(target + path.slice(from.length), files.get(path)!);
        files.delete(path);
      }
      return { name, error: '' };
    }) };
  },
  removeFiles(call) {
    const { files, trash } = partsOf(call);
    const { folder, names, permanent } = call.body as S['RemoveFilesInput'];
    return { results: names.map((name) => {
      const path = [clean(folder), name].filter(Boolean).join('/');
      const node = files.get(path);
      if (!node) return { name, error: 'This file does not exist.' };
      const nodes = below(files, path).map((one): [string, Node] => [one, files.get(one)!]);
      for (const [one] of nodes) files.delete(one);
      if (!permanent) trash.unshift({ id: `${call.world.now()}-${path.split('/').length}-${String(call.world.id()).padStart(12, 'A')}`, path, dir: node.dir, link: node.link, size: node.dir ? 0 : node.size, deleted: call.world.now(), nodes });
      return { name, error: '' };
    }) };
  },
  listTrash: (call) => ({ entries: partsOf(call).trash.map(({ nodes: _, ...entry }) => entry), truncated: false }),
  restoreTrash(call) {
    const { files, trash } = partsOf(call);
    return { results: (call.body as S['TrashIds']).ids.map((id) => {
      const at = trash.findIndex((entry) => entry.id === id);
      if (at < 0) return { name: id, error: 'this entry is not in the trash any more' };
      if (files.has(trash[at]!.path)) return { name: id, error: `${trash[at]!.path} exists already` };
      for (const [path, node] of trash.splice(at, 1)[0]!.nodes) files.set(path, node);
      return { name: id, error: '' };
    }) };
  },
  deleteTrash(call) {
    const { trash } = partsOf(call);
    for (const id of (call.body as S['TrashIds']).ids) trash.splice(trash.findIndex((entry) => entry.id === id) >>> 0, 1);
  },
  emptyTrash: (call) => job(call, 'file.trash_empty', 'Empty the file trash', () => void partsOf(call).trash.splice(0)),
  chmodFile: (call) => void (nodeOf(partsOf(call).files, call.body.path).mode = `0${call.body.mode}`),
  archiveFiles: (call) => job(call, 'files.archive', `Pack ${call.body.path}`, () => void put(call, call.body.names?.length ? [clean(call.body.path), 'files.zip'].filter(Boolean).join('/') : `${clean(call.body.path)}.zip`, '', 2 * MIB)),
  extractFile: (call) => job(call, 'files.extract', `Unpack ${call.body.path}`, () => void partsOf(call).files.set(clean(call.body.path).replace(/\.zip$/i, ''), { dir: true, link: false, text: '', size: 4096, mode: '0755', modified: call.world.now() })),
  searchFiles(call) {
    const text = call.query.get('text') ?? '';
    const matches = [...partsOf(call).files].flatMap(([path, node]) => node.text.split('\n').flatMap((line, i) => (text && line.includes(text) ? [`${path}:${i + 1}:${line}`] : [])));
    return { matches, truncated: false };
  },
} satisfies Record<string, Handler>;
