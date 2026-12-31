import { benchmark } from './benchmark.ts';
import type { components } from '../src/lib/api/schema.d.ts';
import { addApps } from './container-apps.ts';
import { newAi, type Module } from './ai.ts';
import type { AttackState } from './attacks.ts';
import { newLogCheck, type LogState } from './logcheck.ts';
import { newCatalog } from './metrics.ts';
import { newRevisions } from './history.ts';
import { newModules, type ModuleState } from './modules.ts';
import { DAY, MIB } from './shared.ts';

type S = components['schemas'];
export type Listener = (event: { type: string; site_id: number | null; data: unknown }) => void;

export const FEATURES: S['FeatureName'][] = ['databases', 'docker', 'traffic', 'uptime', 'terminal', 'coding', 'ssh', 'assistant', 'agents', 'cloud', 'logcheck', 'diskhealth', 'mail', 'quota', 'errors', 'drives', 'attackmap', 'vpn'];

export const siteConfig = (domain: string, more: Partial<S['SiteConfig']> = {}): S['SiteConfig'] => ({
  kind: 'php', domains: [domain], redirect_domains: [`www.${domain}`], docroot: 'public', php_version: '8.4',
  php: { memory_mb: 256, upload_mb: 64, max_execution_s: 60, max_children: 5, display_errors: false }, front_controller: true, command: [], port: 0,
  limits: { memory_mb: 512, cpu_percent: 100, tasks: 128 }, https_redirect: true, hsts: true, maintenance: false, lock_code: false, writable_paths: ['public/uploads'],
  allow_ips: [], deny_ips: [], rate_limit_rps: 20, login_limit: 10, login_paths: ['/wp-login.php', '/xmlrpc.php'], hotlink_protection: false, redirects: [{ from: '/old', to: '/new', code: 301 }], snippet: '', memcached_mb: 0, redis_mb: 64, basic_auth_users: [], ...more,
});

/** Like internal/jobs/cancel.go: stopping these would leave a site half made. */
export const mustFinish = (kind: string) => /^site\.(create|apply|trash|restore|purge|suspend|resume|ssh_keys)$/.test(kind);

/** Everything one test or developer sees and changes. Nothing is shared between worlds. */
export function newWorld({ state = 'full', role = 'owner', features = FEATURES, empty = false, full = false, module = 'ready', logs = 'found', scripts = 'ready', players, apps }: { state?: S['SessionInfo']['state']; role?: S['User']['role']; features?: S['FeatureName'][]; /** A panel that was just installed. */ empty?: boolean; /** Two apps in containers; with 'broken' the next update fails. */ apps?: 'ready' | 'broken' | 'unplanned'; /** A customer who has used all sites and databases. */ full?: boolean; /** State of the LLM Module. */ module?: Module; /** How the last log check ended. */ logs?: LogState; /** Modules that are scripts, and the backups of stacks. */ scripts?: ModuleState; /** Length of the lists of the module for players. */ players?: number } = {}) {
  const now = Math.floor(Date.now() / 1000);
  let nextId = 1000;
  const certificate = (id: number, domain: string, days: number, more: Partial<S['Certificate']> = {}): S['Certificate'] => ({
    id, name: domain, domains: [domain, `www.${domain}`], kind: 'acme', challenge: 'http-01', state: 'valid', issuer: 'Let’s Encrypt R12', not_after: now + days * DAY, renew_at: now + (days - 30) * DAY, last_error: '', sites: [domain.split('.')[0]!], ...more,
  });
  const site = (id: number, name: string, domain: string, more: Partial<S['Site']> = {}, config: Partial<S['SiteConfig']> = {}): S['Site'] => ({
    id, name, config: siteConfig(domain, config), app: '', state: 'active', last_error: '', disk_bytes: (id * 731) % 4000 * MIB, created_at: now - id * 9 * DAY, trashed_at: 0, certificate: certificate(id, domain, 60), ...more,
  });
  const job = (id: number, kind: string, title: string, jobState: S['Job']['state'], ago: number, more: Partial<S['Job']> = {}): S['Job'] => ({
    id, kind, title, state: jobState, cancelable: ['queued', 'running'].includes(jobState) && !mustFinish(kind), actor: 'owner@example.com', error: '', run_after: 0, created_at: now - ago, started_at: jobState === 'queued' ? 0 : now - ago + 1, finished_at: ['queued', 'running'].includes(jobState) ? 0 : now - ago + 42, ...more,
  });
  const jobs = [
    job(42, 'site.cleanup', 'Remove what copying left in shopstaging', 'queued', 600, { site_id: 6, run_after: now + 7 * DAY }),
    job(41, 'backup.run', 'Back up shop.example.com', 'done', 3600, { site_id: 1, result: 'Snapshot 4f2a91c0' }),
    job(40, 'certificate.renew', 'Renew blog.example.org', 'failed', 7200, { site_id: 2, error: 'Let’s Encrypt could not reach http://blog.example.org/.well-known/acme-challenge/. The domain points to 203.0.113.9.' }),
    job(39, 'site.deploy', 'Deploy docs.example.net', 'done', 9000, { site_id: 3 }),
    job(38, 'system.upgrade', 'Install 4 security updates', 'done', 90_000, { actor: 'system' }),
    job(37, 'stack.update', 'Update minecraft-survival-with-a-long-name to the newest version', 'canceled', 180_000, { stack_id: 1 }),
    ...Array.from({ length: 60 }, (_, i) => job(36 - i > 0 ? 36 - i : 0, 'backup.run', `Back up site ${i + 1}`, 'done' as const, 200_000 + i * 4000)).filter((j) => j.id > 0),
  ];
  const log = ['Preparing', 'Reading the configuration', 'warning: 2 files changed while they were read', 'Done'];

  const world = {
    now: () => Math.floor(Date.now() / 1000),
    /** Notes, tags and favourites, by "site:1" or "stack:1". */
    marks: {} as Record<string, { note: string; tags: string[]; favourite?: boolean }>,
    id: () => ++nextId,
    session: { state, csrf: `csrf-${nextId}`, reauthUntil: 0 },
    user: { id: 1, email: 'owner@example.com', name: 'Robin Owner', role, totp: state !== 'enroll', passkeys: 1, disabled: false, site_ids: [], created_at: now - 200 * DAY } as S['User'],
    /** Of the signed-in user, if that is a customer. */
    limits: { sites: full ? 2 : 5, databases: full ? 2 : 5, disk_mb: 10 * 1024, memory_mb: 512, cpu_percent: 100, shell: true } as S['CustomerLimits'],
    features: new Set(features),
    invites: [{ id: 900, email: 'new.person@example.com', role: 'developer', expires_at: now + DAY }] as S['OpenInvite'][],
    catalog: newCatalog(),
    entrance: '',
    liveUntil: 0,
    liveEvery: 2,
    rebootAt: 0,
    /** What is unusual about the server, see care.ts. */
    care: '',
    /** State of the VPN, see vpn.ts. */
    vpn: '',
    /** Which cloud drives there are, see drives.ts. */
    drives: 'one' as 'none' | 'one' | 'two',
    listeners: new Set<Listener>(),
    emit(type: string, data: unknown, siteId: number | null = null) {
      for (const listener of world.listeners) listener({ type, site_id: siteId, data });
    },
    sites: [
      site(1, 'shop', 'shop.example.com', { certificate: certificate(1, 'shop.example.com', 62) }),
      site(2, 'blog', 'blog.example.org', { certificate: certificate(2, 'blog.example.org', 6, { state: 'failed', last_error: 'The domain does not point to this server.' }), app: 'wordpress' }),
      site(3, 'docs', 'docs.example.net', {}, { kind: 'static', php_version: '', docroot: 'dist' }),
      site(4, 'api', 'api.example.com', {}, { kind: 'app', php_version: '', command: ['node', 'server.js'], port: 3000 }),
      site(5, 'intranet', 'intranet.example.com', { state: 'suspended', disk_bytes: 0 }),
      site(6, 'shopstaging', 'staging.shop.example.com', { parent_id: 1, certificate: undefined }),
      site(7, 'legacy', 'legacy.example.com', { state: 'failed', last_error: 'PHP 7.4 did not start: unknown setting in the snippet.' }, { php_version: '7.4' }),
      site(8, 'old', 'old.example.com', { state: 'trashed', trashed_at: now - 3 * DAY }),
    ],
    databases: [
      { id: 1, engine: 'mariadb', name: 'shop', username: 'shop', size: 420 * MIB, state: 'active', created_at: now - 90 * DAY, site_id: 1 },
      { id: 2, engine: 'mariadb', name: 'blog', username: 'blog', size: 38 * MIB, state: 'active', created_at: now - 60 * DAY, site_id: 2 },
      { id: 3, engine: 'postgresql', name: 'metrics', username: 'metrics', size: 1400 * MIB, state: 'active', created_at: now - 20 * DAY },
    ] as S['Database'][],
    dnsLookup: false,
    dnsRecords: [
      { id: 1, domain: 'shop.example.com', dns_account_id: 1, state: 'ok', addresses: ['203.0.113.10'], last_error: '', changed_at: now - 3 * DAY },
      { id: 2, domain: 'old.example.com', dns_account_id: 1, state: 'failed', addresses: [], last_error: "old.example.com already points to 198.51.100.7, and the panel didn't write that record. Change it at the provider, or delete it and try again", changed_at: now - 600 },
    ] as S['DnsRecord'][],
    dnsAccounts: [{ id: 1, name: 'Main zone', provider: 'hetzner', created_at: now - 80 * DAY }] as S['DnsAccount'][],
    stacks: [
      { id: 1, name: 'minecraft', recipe: 'minecraft-java', state: 'active', app_update: { image: 'itzg/minecraft-server', from: '2026.12', to: '2026.12.1-java25', small: true, failed: false }, auto_update: { enabled: false, hour: 5 }, last_error: '', limits: { memory_mb: 4096, cpu_percent: 300, tasks: 512 }, ports: [{ port: 25565, container_port: 25565, protocol: 'tcp', open: true, http: false, sources: [] }], created_at: now - 40 * DAY, compose: 'services:\n  server:\n    image: itzg/minecraft-server:2026.12\n    volumes:\n      - data:/data\nvolumes:\n  data:\n', containers: [{ id: 'a1b2c3d4e5f6', name: 'minecraft-server-1', image: 'itzg/minecraft-server:2026.12', state: 'running', status: 'Up 6 days (healthy)' }], memory: 2800 * MIB, console: true, volumes: ['data'], restart_needed: true, fields: [{ name: 'eula', value: 'true', set: true }, { name: 'motd', value: 'Welcome back', set: true }, { name: 'type', value: 'PAPER', set: true }, { name: 'max_players', value: '12', set: true }] },
      { id: 2, name: 'uptimekuma', recipe: '', state: 'stopped', last_error: '', limits: { memory_mb: 512, cpu_percent: 50, tasks: 128 }, ports: [{ port: 3001, container_port: 3001, protocol: 'tcp', open: false, http: true }, { port: 0, container_port: 9100, protocol: 'tcp', open: false, http: false }], created_at: now - 12 * DAY, compose: 'services:\n  app:\n    image: louislam/uptime-kuma:2\n', containers: [], memory: 0, console: false, volumes: [], restart_needed: false },
    ] as S['Stack'][],
    blocks: { countries: ['KP'], networks: ['203.0.113.0/25'], allow: [], web: false, ranges: 9, applied_at: now - DAY } as S['Blocks'],
    probes: true,
    emailMinutes: 5,
    bans: [
      { address: '203.0.113.77', tool: 'fail2ban', reason: 'sshd', since: now - 600, until: now + 3000 },
      { address: '2001:db8:bad::7', tool: 'fail2ban', reason: 'bulwarkcp-probes', since: now - 5000, until: now + DAY },
    ] as S['Ban'][],
    firewall: {
      active: true, pending: false, changed: false, ruleset: 'table inet bulwarkcp {\n\tchain input {\n\t\ttype filter hook input priority filter; policy drop;\n\t}\n}\n',
      rules: [
        { id: 1, port: 22, port_end: 0, protocol: 'tcp', sources: ['198.51.100.0/24'], rate_per_minute: 20, comment: 'SSH from the office', enabled: true },
        { id: 2, port: 80, port_end: 0, protocol: 'tcp', sources: [], rate_per_minute: 0, comment: 'HTTP', enabled: true },
        { id: 3, port: 443, port_end: 0, protocol: 'tcp', sources: [], rate_per_minute: 0, comment: 'HTTPS', enabled: true },
        { id: 4, port: 25565, port_end: 0, protocol: 'tcp', sources: [], rate_per_minute: 0, comment: '', enabled: true, stack: 'minecraft', stack_id: 1 },
      ],
    } as S['Firewall'],
    backupTargets: [{ id: 1, name: 'Storage box', repository: 's3:https://s3.example.net/backups', kind: 's3', signed_out: false, check_days: 7, check_load: false, last_check_at: now - 2 * DAY, last_check_ok_at: now - 2 * DAY + 600, created_at: now - 70 * DAY }] as S['BackupTarget'][],
    cloudSignIn: undefined as (S['CloudSignInInput'] & { state: string }) | undefined,
    backupPlan: { target_id: 1, hour: 3, keep_daily: 7, keep_weekly: 4, keep_monthly: 6, enabled: true, last_run_at: now - 80_000, last_ok_at: now - 80_000, format: 'snapshots', second_target_id: 0, second_last_ok_at: 0, zip_encrypted: false } as S['BackupPlan'],
    jobs,
    logs: new Map(jobs.map((j) => [j.id, [...log]])),
    alerts: [
      { id: 1, severity: 'critical', title: 'Certificate of blog.example.org expires in 6 days', detail: 'Renewal failed: the domain does not point to this server.', opened_at: now - 7200, resolved_at: 0, read: false, site_id: 2, page: '/certificates?site=2' },
      { id: 2, severity: 'warning', title: 'BulwarkCP 0.2.0 is available', detail: 'Install it under System, Updates.', opened_at: now - 30_000, resolved_at: 0, read: false, page: '/system/updates' },
      { id: 3, severity: 'info', title: 'Disk usage back below 85 %', detail: 'The root file system has 212 GiB in use.', opened_at: now - 4 * DAY, resolved_at: now - 3 * DAY, read: false },
      { id: 4, severity: 'info', title: 'An AI change waits for approval', detail: 'Ops agent: Remove an unknown setting from the PHP snippet of legacy', opened_at: now - 90, resolved_at: 0, read: false, page: '/agents?change=1' },
    ] as S['Alert'][],
    benchmarks: [benchmark(now - 7200, { disk: true, network: true, processor: true }), benchmark(now - 90 * 86_400, { disk: true, network: false, processor: false })],
    uptime: [
      { id: 1, url: 'https://shop.example.com/', keyword: 'Cart', interval_s: 60, enabled: true, state: 'up', last_ms: 84, last_error: '', checked_at: now - 30, site_id: 1, availability: 99.94, watched_since: now - 12 * DAY },
      { id: 2, url: 'https://legacy.example.com/', keyword: '', interval_s: 300, enabled: true, state: 'down', last_ms: 0, last_error: 'Status 502', checked_at: now - 120, site_id: 7 },
      { id: 3, kind: 'certificate', url: 'mail.example.com:993', keyword: '', interval_s: 86_400, enabled: true, state: 'up', last_ms: 41, last_error: '', checked_at: now - 9000, alert_after: 1, options: { warn_days: 21 } },
      { id: 4, kind: 'file', url: 'var/export/orders.csv', keyword: '', interval_s: 3600, enabled: true, state: 'up', last_ms: 0, last_error: '', checked_at: now - 1800, alert_after: 1, options: { max_age_minutes: 1440, min_bytes: 1024 }, site_id: 1 },
      { id: 5, kind: 'tcp', url: 'db.example.net:5432', keyword: '', interval_s: 300, enabled: false, state: 'unknown', last_ms: 0, last_error: '', checked_at: 0 },
    ] as S['UptimeCheck'][],
    mutes: { until: 0, sites: [] } as S['AlertMutes'],
    domainExpiry: false,
    channels: [{ id: 1, name: 'Ops mail', kind: 'email', min_severity: 'warning', enabled: true, last_error: '' }] as S['Channel'][],
    users: [] as S['User'][],
    passkeys: [{ id: 1, name: 'Laptop', created_at: now - 90 * DAY, last_used_at: now - 4000 }] as S['Passkey'][],
    sessions: [
      { id: 1, ip: '198.51.100.24', user_agent: 'Mozilla/5.0 (X11; Linux x86_64; rv:148.0) Gecko/20100101 Firefox/148.0', created_at: now - 8000, seen_at: now, current: true },
      { id: 2, ip: '203.0.113.80', user_agent: 'Mozilla/5.0 (iPhone; CPU iPhone OS 19_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/19.1 Mobile/15E148 Safari/604.1', created_at: now - 3 * DAY, seen_at: now - 40_000, current: false },
    ] as S['Session'][],
    tokens: [
      { id: 1, name: 'Deploy script', read_only: false, expires_at: now + 50 * DAY, created_at: now - 40 * DAY, last_used_at: now - 9000 },
      { id: 2, name: 'Status page', read_only: true, expires_at: now - DAY, created_at: now - 91 * DAY, last_used_at: 0 },
    ] as S['ApiToken'][],
    settings: { require_2fa: true, acme_email: 'admin@example.com', acme_staging: false, hostname: 'panel.example.com', panel_ips: ['198.51.100.0/24'], confirm_actions: true, auto_security_updates: true, php_way_back: true, back_up_first: false, auto_restart_hour: -1, http2: true, http3: true, save_memory: true, languages: ['de', 'es', 'fr', 'it', 'ja', 'ko', 'nl', 'ru', 'zh'], report: 'weekly' } as S['PanelSettings'],
    extensions: [
      { name: 'imap', description: 'IMAP module for PHP', installed: false, needed: false }, { name: 'ldap', description: 'LDAP module for PHP', installed: false, needed: false },
      { name: 'mysql', description: 'MySQL module for PHP', installed: true, needed: true }, { name: 'solr', description: 'PHP extension for communicating with Apache Solr server', installed: false, needed: false },
      { name: 'xml', description: 'DOM, SimpleXML, XML, and XSL module for PHP', installed: true, needed: false }, { name: 'zip', description: 'Zip module for PHP', installed: true, needed: false },
    ] as S['PhpExtension'][],
    wordpress: { version: '7.0.2', updates: [{ kind: 'core', name: 'WordPress', from: '7.0.2', to: '7.1' }, { kind: 'plugin', name: 'Contact Form 7', from: '6.1.1', to: '6.1.4' }], checked_at: now - 9000, auto_update: false } as S['WordPressState'],
    modules: newModules(scripts, now, players),
    revisions: newRevisions(now),
    ai: newAi(module),
    attacks: { state: 'found' as AttackState, place: undefined as S['MapPlace'] | undefined },
    logCheck: newLogCheck(logs, module !== 'missing' && logs !== 'none', now),
    conversations: [{ id: 1, title: 'Why does legacy.example.com return 502?', updated_at: now - 5000, provider: 'anthropic', messages: [{ role: 'user', text: 'Why does legacy.example.com return 502?' }, { role: 'assistant', text: 'PHP-FPM does not start: the snippet contains an unknown setting. I prepared a change that removes it.', tools: ['get_site', 'get_site_logs'], change_set_id: 1 }] }, { id: 2, title: 'How much memory does shop need?', updated_at: now - 4 * DAY, provider: 'google', messages: [{ role: 'user', text: 'How much memory does shop need?' }, { role: 'assistant', text: 'About 300 MB at its busiest hour. The limit of 512 MB leaves enough room.', tools: ['get_site'] }] }, { id: 3, title: 'Tidy up old backups', updated_at: now - 9 * DAY, provider: 'anthropic', closed: 'full', messages: [{ role: 'user', text: 'Tidy up old backups' }, { role: 'assistant', text: 'The plan keeps seven daily, four weekly and six monthly backups.' }] }] as S['AiConversation'][],
    agents: [
      { id: 1, name: 'Ops agent', owner: 'owner@example.com', policy: 'sites: ["shop", "blog"]\nallow:\n  observe: "*"\n  reversible: {tools: "*", approval: none}\n  change: {tools: "*", approval: required}\nbudget: {calls_per_minute: 30, calls_per_day: 2000, changes_per_hour: 10}\ntoken_minutes: 60\n', paused: false, paused_reason: '', calls_24h: 37, created_at: now - 15 * DAY, app: 'Claude Code', has_token: true },
      { id: 2, name: 'Night watch', owner: 'owner@example.com', policy: '# only what it needs\nsites: ["*"]\nallow:\n  observe: [get_*, list_*]\ndeny: [get_site_logs]\n', paused: true, paused_reason: 'Too many calls that were not allowed', calls_24h: 0, created_at: now - 2 * DAY },
    ] as S['Agent'][],
    changeSets: [
      { id: 1, digest: 'digest-1', tool: 'update_site', tier: 'change', summary: 'Remove an unknown setting from the PHP snippet of legacy', diff: '- php_snippet: php_admin_value[foo] = 1\n-   pm = ondemand\n+ php_snippet: pm = ondemand\n', reason: 'PHP-FPM refuses to start.', state: 'pending', undoable: true, created_at: now - 90, expires_at: now + 810, comment: '', agent: 'Ops agent', site_id: 7 },
      { id: 2, digest: 'digest-2', tool: 'restart_site', tier: 'reversible', summary: 'Restart shop', diff: '', reason: 'Memory grew for two hours.', state: 'applied', undoable: false, created_at: now - DAY, expires_at: 0, comment: '', agent: 'Ops agent', site_id: 1 },
      { id: 3, digest: 'digest-3', tool: 'trash_site', tier: 'destructive', summary: 'Move the site legacy to the trash', diff: '- state: active\n+ state: in trash\n', reason: 'Nobody has opened it for a year.', state: 'pending', undoable: false, created_at: now - 60, expires_at: now + 840, comment: '', site_id: 7 },
      { id: 4, digest: 'digest-4', tool: 'update_site', tier: 'change', summary: 'Give shop more PHP workers', diff: '- php_workers: 5\n+ php_workers: 10\n', reason: 'Requests wait for a free worker.', state: 'applied', undoable: true, created_at: now - 2 * DAY, expires_at: 0, comment: 'Good idea', agent: 'Ops agent', site_id: 1, job_id: 41 },
    ] as S['ChangeSet'][],
  };
  world.users = [world.user, { ...world.user, id: 2, email: 'dev@example.com', name: 'Dana Dev', role: 'developer', site_ids: [1, 6], passkeys: 0 }, { ...world.user, id: 3, email: 'viewer@example.com', name: 'Vic Viewer', role: 'viewer', totp: true, passkeys: 0, disabled: true }];
  world.users.push({ ...world.user, id: 4, email: 'customer@example.com', name: 'Casey Customer', role: 'customer', site_ids: [3, 5], passkeys: 0, customer: { limits: { sites: 5, databases: 5, disk_mb: 10 * 1024, memory_mb: 512, cpu_percent: 100, shell: false }, sites: 2, databases: 3, disk_bytes: 4198 * MIB, backup_bytes: 1229 * MIB } });
  if (apps) addApps(world, apps);
  if (role === 'customer') {
    const own = ({ site_id }: { site_id?: number | null }) => site_id === 1 || site_id === 2;
    Object.assign(world.user, { email: 'customer@example.com', name: 'Casey Customer', site_ids: apps ? [1, 2, 9] : [1, 2] });
    Object.assign(world, { sites: world.sites.filter(({ id, container_app }) => id < 3 || (container_app && id === 9)), databases: world.databases.filter(own), alerts: world.alerts.filter(own), jobs: world.jobs.filter(own), stacks: [], uptime: [] });
  }
  if (scripts === 'untargeted') world.backupTargets = [];
  if (empty) Object.assign(world, { sites: [], stacks: [], databases: [], alerts: [], jobs: [], uptime: [], channels: [], backupTargets: [], benchmarks: [], revisions: [] });
  return world;
}
export type World = ReturnType<typeof newWorld>;
