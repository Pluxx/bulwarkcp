import type { components } from '../src/lib/api/schema.d.ts';
import { MockError, startJob, type Handler } from './handlers.ts';
import { probe } from './benchmark.ts';
import { virtualMetrics } from './metrics.ts';
import type { World } from './world.ts';

type S = components['schemas'];
const MIB = 1024 ** 2;
const DAY = 86_400;
const TOKEN = 'mock-ssh-token';

/** `care=` in /api/__mock, several with commas: rebuild, unsaved, nokeys, foreign, noquota, noswap, noclock, nodisks, nomail, stuck, virtual, traffic, nocertificates, probe. */
function newCare(world: World) {
  const has = (name: string) => world.care.split(',').includes(name);
  const now = world.now();
  return {
    backup: {
      ...(!has('unsaved') && { plan: { target_id: 1, hour: 2, keep_daily: 7, keep_weekly: 4, keep_monthly: 6, enabled: true } }),
      last_run_at: has('unsaved') ? 0 : now - 30_000, last_ok_at: has('unsaved') ? 0 : now - 30_000, stored_bytes: has('unsaved') ? 0 : 48 * MIB, password_set: !has('unsaved'),
    } as S['PanelBackup'],
    snapshots: (has('unsaved') ? [] : [0, 1, 2]).map((i) => ({ id: `${i}c41f0a9be72`, time: new Date((now - 30_000 - i * DAY) * 1000).toISOString(), size: (11 + i) * MIB, format: 'snapshots', encrypted: true, download: false })) as S['Snapshot'][],
    rebuild: (has('rebuild') ? [
      { id: 1, kind: 'component', name: 'php8.4', state: 'done', error: '' }, { id: 2, kind: 'site', name: 'shop', state: 'failed', error: 'The backup of this site could not be read: the target did not answer.' },
      { id: 3, kind: 'site', name: 'blog', state: 'waiting', error: '' }, { id: 4, kind: 'stack', name: 'minecraft', state: 'waiting', error: '' },
    ] : []) as S['RebuildItem'][],
    ssh: { installed: true, port: 22, root_login: 'keys', password_login: true, admins: [{ user: 'root', keys: 0 }, { user: 'robin', keys: has('nokeys') ? 0 : 2 }, { user: 'deploy', keys: 0 }], pending_until: has('stuck') ? now - 60 : 0, foreign: has('foreign') } as S['SshSettings'],
    sshBefore: undefined as S['SshSettings'] | undefined,
    time: { zone: 'Europe/Berlin', service: has('noclock') ? '' : 'systemd-timesyncd', synced: !has('noclock') },
    swap: { file_bytes: 0, active: false, other_bytes: 0, used_bytes: 0, free_bytes: 212 * 1024 * MIB, suggested_mb: has('noswap') ? 0 : 2048, problem: has('noswap') ? 'container' : '' } as S['Swap'],
    held: ['mariadb-server'],
    ended: new Set<number>(),
    disks: (has('nodisks') ? [] : [
      { name: 'nvme0n1', model: 'SAMSUNG MZVL21T0HCLR', state: 'ok', reasons: [], hours: 9120, temperature: 38, wear_percent: 12, bad_sectors: 0, test: 'passed', checked_at: now - 9000 },
      { name: 'sda', model: 'ST8000NM000A', state: 'warning', reasons: ['reallocated', 'pending'], hours: 31_400, temperature: 34, bad_sectors: 16, checked_at: now - 9000 },
      { name: 'sdb', model: '', state: 'unknown', reasons: ['unsupported'], checked_at: now - 9000 },
    ]) as S['DiskHealth'][],
    mail: {
      host: has('nomail') ? '' : 'smtp.example.net', port: 587, security: 'starttls', username: has('nomail') ? '' : 'server@example.net', password_set: !has('nomail'), sender: has('nomail') ? '' : 'server@example.net', hourly_limit: 100,
      sites: has('nomail') ? [] : [{ site_id: 1, site: 'shop', sent: 214, failed: 0, refused: 0, last_error: '' }, { site_id: 2, site: 'blog', sent: 100, failed: 3, refused: 41, last_error: '550 5.7.1 Sender address rejected' }],
    } as S['Mail'],
    quota: {
      active: !has('noquota'), problem: has('noquota') ? 'kernel' : '',
      sites: [{ site: 'shop', used: 9300 * MIB, limit: 10_240 * MIB }, { site: 'blog', used: 731 * MIB, limit: 10_240 * MIB }, { site: 'docs', used: 120 * MIB, limit: 0 }],
    } as S['Quota'],
  };
}
const states = new WeakMap<World, ReturnType<typeof newCare>>();
export function careOf(world: World) {
  const state = states.get(world) ?? newCare(world);
  states.set(world, state);
  return state;
}

/** Like the agent: without a confirmation the settings of before come back. */
function sshOf(world: World) {
  const care = careOf(world);
  if (care.sshBefore && care.ssh.pending_until && care.ssh.pending_until <= world.now()) Object.assign(care, { ssh: care.sshBefore });
  return care.ssh;
}
/** Like the agent writes them: the user stands before the name unless it is root, because any program can choose its name. */
const LINES = ['nginx[812]: 2026/12/26 02:11:40 [warn] 812#812: *5 an upstream response is buffered to a temporary file', 'systemd[1]: Started bulwarkcp-api.service - BulwarkCP panel.', 'sshd[4711]: Accepted publickey for robin from 198.51.100.24 port 51122 ssh2: ED25519 SHA256:mock', 'mariadbd[903]: [ERROR] Aborted connection 88 to db: "shop" user: "shop" host: "localhost"', 'kernel: nvme nvme0: 16/0/0 default/read/poll queues', '(s_shop) sshd[5120]: Accepted password for root'];

/** Looking after the server (ADR 33). */
const GB = 1e9;
/** Several months that a server has counted; without `traffic` nobody counts. */
function newTraffic(world: World): S['ServerTraffic'] {
  if (!world.care.split(',').includes('traffic')) return { plan: { enabled: false, limit_gb: 0, received: false, start_day: 1 }, used: 0, months: [] };
  const start = (back: number) => Date.UTC(2026, 11 - back, 1) / 1000;
  const months = [[90, 921], [140, 660], [118, 702]].map(([received, sent], back) => ({ start: start(back), since: start(back) + (back === 2 ? 11 * 86_400 : 0), received: received! * GB, sent: sent! * GB }));
  return { plan: { enabled: true, limit_gb: 1000, received: false, start_day: 1 }, used: months[0]!.sent, months };
}
const traffic = new WeakMap<World, S['ServerTraffic']>();
const virtual = new WeakMap<World, ReturnType<typeof virtualMetrics>>();
/** The catalog of the server; a virtual one has more in it. */
export function catalogOf(world: World) {
  if (!world.care.split(',').includes('virtual')) return world.catalog;
  if (!virtual.has(world)) virtual.set(world, virtualMetrics());
  return [...world.catalog, ...virtual.get(world)!];
}

const probes = new WeakMap<World, S['Probe']>();
function probeOf(world: World): S['Probe'] {
  if (!probes.has(world)) probes.set(world, world.care.split(',').includes('probe') ? probe(world.now(), 72) : { results: [] });
  return probes.get(world)!;
}

export const careHandlers = {
  getProbe: ({ world }) => probeOf(world),
  startProbe({ world, body }) {
    const now = world.now();
    probes.set(world, { plan: { ...body, started_at: now, ends_at: now + body.days * 86_400, next_at: now }, results: [] });
  },
  stopProbe({ world }) {
    const { plan, results } = probeOf(world);
    if (plan) probes.set(world, { plan: { ...plan, next_at: 0, ends_at: world.now() }, results });
  },
  getServerTraffic({ world }) {
    if (!traffic.has(world)) traffic.set(world, newTraffic(world));
    return traffic.get(world)!;
  },
  setServerTraffic({ world, body }) {
    if (body.start_day > 28) throw new MockError(422, 'invalid', 'Choose a day from 1 to 28.', 'start_day');
    traffic.set(world, { ...newTraffic(world), ...traffic.get(world), plan: body });
  },
  getPanelBackup: ({ world }) => careOf(world).backup,
  setPanelBackup({ world, body: { password, ...plan } }) {
    const { backup } = careOf(world);
    if (password !== undefined && password.length < 12) throw new MockError(422, 'invalid', 'Use at least 12 characters.', 'password');
    const made = !password && !backup.password_set;
    Object.assign(backup, { plan, password_set: true });
    return { ...backup, ...(made && { password: 'mock-panel-password-Zk3v' }) };
  },
  runPanelBackup: ({ world }) => startJob(world, 'panel.backup', 'Back up the panel', {
    onDone() {
      const care = careOf(world);
      Object.assign(care.backup, { last_run_at: world.now(), last_ok_at: world.now(), stored_bytes: 48 * MIB });
      care.snapshots.unshift({ id: `f${world.id()}aa10c2`, time: new Date().toISOString(), size: 11 * MIB, format: 'snapshots', encrypted: true, download: false } as S['Snapshot']);
    },
  }),
  listPanelBackups: ({ world }) => careOf(world).snapshots,
  getPanelRebuild: ({ world }) => careOf(world).rebuild,
  startPanelRebuild({ world }) {
    const { rebuild } = careOf(world);
    const open = rebuild.filter(({ state }) => state === 'waiting' || state === 'failed');
    if (open[0]) Object.assign(open[0], { state: 'running', error: '' });
    return startJob(world, 'panel.rebuild', 'Set up what is missing', { onDone: () => open.forEach((item) => Object.assign(item, { state: 'done', error: '' })) });
  },
  endPanelRebuild: ({ world }) => void (careOf(world).rebuild = []),

  getSsh: ({ world }) => sshOf(world),
  changeSsh({ world, body }) {
    const now = sshOf(world);
    if (!body.password_login && !now.admins.some(({ keys }) => keys)) throw new MockError(409, 'no_key', 'No account that can become root has a key.', 'password_login');
    if (body.port >= 1024 && body.port !== now.port) throw new MockError(409, 'port_high', 'Choose a port below 1024.');
    const until = world.now() + 120;
    Object.assign(careOf(world), { sshBefore: { ...now, pending_until: 0 }, ssh: { ...now, ...body, pending_until: until } });
    return { confirm_token: TOKEN, until };
  },
  confirmSsh({ world, body }) {
    const now = sshOf(world);
    if (now.pending_until && now.pending_until < world.now()) throw new MockError(409, 'not_restored', 'The previous settings are not back yet.');
    if (!now.pending_until || body.confirm_token !== TOKEN) throw new MockError(409, 'reverted', 'The time is over: the previous settings are back.');
    now.pending_until = 0;
  },

  getTime: ({ world }) => ({ ...careOf(world).time, now: world.now() }),
  setTime({ world, body }) {
    const { time } = careOf(world);
    if (body.zone === 'Europe/Atlantis') throw new MockError(400, 'invalid', 'This time zone does not exist.', 'zone');
    Object.assign(time, { zone: body.zone, ...(body.sync && { service: 'systemd-timesyncd', synced: true }) });
    return { ...time, now: world.now() };
  },
  getSwap: ({ world }) => careOf(world).swap,
  setSwap: ({ world, body }) => startJob(world, 'system.swap', body.size_mb ? 'Set up the swap file' : 'Remove the swap file', { onDone: () => Object.assign(careOf(world).swap, { file_bytes: body.size_mb * MIB, active: body.size_mb > 0, suggested_mb: body.size_mb ? 0 : 2048 }) }),
  readSystemLog({ query }) {
    const [source, priority, q] = [query.get('source') ?? 'all', query.get('priority'), (query.get('q') ?? '').toLowerCase()];
    const wanted = LINES.filter((line) => (source === 'all' || line.startsWith(source === 'signin' ? 'sshd' : source)) && (!priority || /\[(warn|ERROR)\]/.test(line)) && (priority !== 'err' || line.includes('[ERROR]')) && line.toLowerCase().includes(q));
    const count = Math.min(Number(query.get('lines') ?? 200), 1000);
    return { lines: wanted.length ? Array.from({ length: count }, (_, i) => `2026-12-26T02:${String(10 + Math.floor(i / 20) % 50).padStart(2, '0')}:${String((i * 3) % 60).padStart(2, '0')}+01:00 ${wanted[i % wanted.length]}`) : [], truncated: count === 1000 };
  },
  listProcesses: ({ world }) => Array.from({ length: 260 }, (_, i) => ({
    pid: 400 + i * 7, user: ['root', 's_shop', 'www-data', 'mysql'][i % 4]!, command: ['/usr/sbin/nginx -g daemon off;', 'php-fpm: pool shop', 'nginx: worker process', '/usr/sbin/mariadbd'][i % 4]!, cpu: ((i * 13) % 90) / 10, memory: ((i * 17) % 300) * MIB,
    ...(i % 4 === 1 && { started: 90_000 + i, endable: true }),
  })).filter(({ pid }) => !careOf(world).ended.has(pid)),
  endProcess: ({ world, body }) => void careOf(world).ended.add(body.pid),
  listPackages: ({ world }) => [{ name: 'openssl', current: '3.0.13-0ubuntu3.6', candidate: '3.0.13-0ubuntu3.7', security: true }, { name: 'curl', current: '8.5.0-2ubuntu10.6', candidate: '8.5.0-2ubuntu10.7', security: true }, { name: 'git', current: '1:2.43.0-1ubuntu7.3', candidate: '1:2.43.0-1ubuntu7.4', security: false }, { name: 'mariadb-server', current: '1:10.11.13-0ubuntu0.24.04.1', candidate: '1:10.11.14-0ubuntu0.24.04.1', security: false }]
    .map((item) => ({ ...item, ...(careOf(world).held.includes(item.name) && { held: true }) })),
  listHeldPackages: ({ world }) => ({ names: careOf(world).held }),
  holdPackage({ world, body }) {
    const care = careOf(world);
    care.held = [...care.held.filter((name) => name !== body.name), ...(body.held ? [body.name] : [])];
  },

  listDiskHealth: ({ world }) => careOf(world).disks,
  testDisk: ({ world, body }) => void Object.assign(careOf(world).disks.find(({ name }) => name === body.name)!, { test: 'running' }),
  getMail: ({ world }) => careOf(world).mail,
  setMail({ world, body: { password, ...body } }) {
    const { mail } = careOf(world);
    return Object.assign(mail, body, password !== undefined && { password_set: password !== '' });
  },
  testMail({ world }) {
    if (careOf(world).mail.host.startsWith('wrong')) throw new MockError(502, 'send_failed', 'The mail provider refused the user name or the password.');
  },
  getQuota: ({ world }) => careOf(world).quota,
} satisfies Record<string, Handler>;
