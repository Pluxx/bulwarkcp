import type { components } from '../src/lib/api/schema.d.ts';
import { drop, find, MockError, startJob, type Handler } from './handlers.ts';
import { unpackCopy } from './sites.ts';
import { MIB, perWorld } from './shared.ts';
import type { World } from './world.ts';

type Snapshot = components['schemas']['Snapshot'];
type Plan = components['schemas']['BackupPlan'];
const snapshot = (id: string, time: string, size: number): Snapshot => ({ id, time, size: size * MIB, format: 'snapshots', encrypted: true, download: false });
const zip = (digit: string, time: string, size: number, encrypted: boolean): Snapshot => ({ id: digit.repeat(64), time, size: size * MIB, format: 'zip', encrypted, file: `shop-${time.slice(0, 10)}.zip`, download: true });
const { get: marksOf } = perWorld(() => new Map<string, { note?: string; kept?: boolean }>());
const { get: snapshotsOf } = perWorld((world) => {
  const ago = (hours: number) => new Date((world.now() - hours * 3600) * 1000).toISOString();
  return [
    ...(world.backupPlan.format === 'zip' ? [zip('a', ago(6), 812, true), zip('b', ago(28), 809, false)] : []),
    snapshot('4f2a91c04f2a91c0', ago(30), 512), snapshot('8be011d78be011d7', ago(54), 509), snapshot('c71d20aac71d20aa', ago(24 * 8), 471),
  ];
});
/** ZIP files on this server and at Google Drive, where the last run failed, and a OneDrive that has to be connected again. */
export function twoPlaces(world: World): void {
  const at = world.now() - 9 * 86_400;
  world.backupTargets.push(
    { id: 2, name: 'On this server', repository: 'local:main', kind: 'local', signed_out: false, check_days: 0, check_load: false, last_check_at: 0, last_check_ok_at: 0, created_at: at }, { id: 3, name: 'Drive', repository: 'gdrive:BulwarkCP', kind: 'gdrive', signed_out: false, check_days: 0, check_load: false, last_check_at: 0, last_check_ok_at: 0, created_at: at },
    { id: 4, name: 'Office', repository: 'onedrive:BulwarkCP', kind: 'onedrive', signed_out: true, check_days: 0, check_load: false, last_check_at: 0, last_check_ok_at: 0, created_at: at }, { id: 5, name: 'Old box', repository: 'rest:https://backup.example.net/web1/', kind: 'rest', signed_out: false, check_days: 0, check_load: false, last_check_at: 0, last_check_ok_at: 0, created_at: at },
  );
  Object.assign(world.backupPlan, { target_id: 2, second_target_id: 3, second_last_ok_at: world.now() - 170_000, format: 'zip', zip_encrypted: true });
}
/** Like nextPlan in internal/api/backups.go: what is left out stays, and the password is only shown when the panel made it. */
function nextPlan(world: World, old: Plan, { zip_password: password, generate_zip_password: make, ...body }: Plan): { plan: Plan; made?: string } {
  const plan = { ...old, ...body };
  for (const [field, id] of [['target_id', plan.target_id], ['second_target_id', plan.second_target_id]] as const) {
    if (!id) continue;
    const { kind, name } = find(world.backupTargets, id);
    if (plan.format === 'zip' && kind === 'rest') throw new MockError(400, 'invalid', `The target ${name} takes only snapshots. Choose another target or snapshots.`, 'format');
    if (field === 'second_target_id' && id === plan.target_id) throw new MockError(400, 'invalid', 'Choose another target for the second backup.', field);
  }
  if (password && password.length < 12) throw new MockError(400, 'invalid', 'The password needs at least 12 characters.', 'zip_password');
  if (make) return { plan: { ...plan, zip_encrypted: true }, made: 'fallow-ember-quartz-drift-2093' };
  return { plan: password === undefined ? plan : { ...plan, zip_encrypted: password !== '' } };
}
/** Plans of the other sites, once somebody used one for all. */
const planned = perWorld(() => new Map<number, Plan>());
const planOf = (world: World, siteId: string | undefined) => (siteId === '1' ? world.backupPlan : planned.get(world).get(Number(siteId)) ?? { target_id: 0, hour: 3, keep_daily: 7, keep_weekly: 4, keep_monthly: 6, enabled: false });

/** The second place misses the last run, and its ZIP files differ from those of the first, so tests see a mix-up. */
function listAt(world: World, siteId: string | undefined, place: string | null | undefined): Snapshot[] {
  const plan = planOf(world, siteId);
  const second = place === 'second';
  const target = second ? plan.second_target_id : plan.target_id;
  if (!target) return [];
  const here = find(world.backupTargets, target).kind === 'local';
  return snapshotsOf(world).slice(second ? 1 : 0).map((one) => {
    const id = second ? one.id.replaceAll('b', 'c') : one.id;
    return { ...one, id, download: one.format === 'zip' && here, kept: false, note: '', ...marksOf(world).get(id) };
  });
}

export const backupHandlers = {
  listBackupPlans: ({ world }) => (world.backupPlan.target_id ? [{ site_id: 1, plan: world.backupPlan }, ...[...planned.get(world)].map(([site_id, plan]) => ({ site_id, plan }))] : []),
  planMissingBackups({ world, body }) {
    const plans = new Map(world.sites.filter(({ id, state }) => id !== 1 && state !== 'trashed').map(({ id }) => [id, nextPlan(world, { ...body, zip_encrypted: false }, { ...body, enabled: true }).plan]));
    planned.set(world, plans);
    return [...plans].map(([site_id, plan]) => ({ site_id, plan }));
  },
  setBackupPlan({ world, params, body }) {
    const { plan, made } = nextPlan(world, planOf(world, params.site_id), body);
    if (params.site_id === '1') Object.assign(world.backupPlan, plan);
    else planned.set(world, new Map(planned.get(world)).set(Number(params.site_id), plan));
    return made ? { zip_password: made } : {};
  },
  getBackupPlan: ({ world, params }): Plan => planOf(world, params.site_id),
  getBackupStatus({ world, params }): components['schemas']['BackupStatus'] {
    const plan = planOf(world, params.site_id);
    if (!plan.target_id) return { state: 'none', last_ok_at: 0 };
    const { last_ok_at: ok = 0, last_run_at: run = 0 }: Plan = plan;
    return { state: run > ok ? 'failed' : ok ? 'ok' : plan.enabled ? 'never' : 'off', last_ok_at: ok, ...(plan.second_target_id && { second: { state: !plan.second_last_ok_at ? 'never' : run > plan.second_last_ok_at ? 'failed' : 'ok', last_ok_at: plan.second_last_ok_at ?? 0 } }) };
  },
  listBackups: ({ world, params, query }) => listAt(world, params.site_id, query.get('place')),
  downloadBackup: () => Buffer.from('PK'),
  startCloudSignIn({ world, body }): components['schemas']['CloudSignIn'] {
    const kind = body.target_id ? find(world.backupTargets, body.target_id).kind : body.kind;
    if (!body.target_id && (!body.client_id || !body.client_secret)) throw new MockError(400, 'invalid', 'Enter the client ID of your app.', 'client_id');
    const state = `s${world.id()}`;
    world.cloudSignIn = { ...body, kind, state };
    const redirect = kind === 'gdrive' ? 'http://127.0.0.1:53682/' : 'http://localhost:53682/';
    const host = kind === 'gdrive' ? 'https://accounts.google.com/o/oauth2/v2/auth' : 'https://login.microsoftonline.com/common/oauth2/v2.0/authorize';
    return { url: `${host}?state=${state}`, redirect_uri: redirect, expires_at: world.now() + 900 };
  },
  finishCloudSignIn({ world, body }): components['schemas']['CloudConnected'] {
    if (!/^http:\/\/(127\.0\.0\.1|localhost)/.test(body.address)) throw new MockError(400, 'invalid', 'Copy the whole address from the address bar of the browser. It starts with http://127.0.0.1 or http://localhost.', 'address');
    const wait = world.cloudSignIn;
    if (!wait || new URL(body.address).searchParams.get('state') !== wait.state) throw new MockError(400, 'invalid', 'This sign-in is over, or another browser started it. Start again.', 'address');
    world.cloudSignIn = undefined;
    if (wait.target_id) return (find(world.backupTargets, wait.target_id).signed_out = false), { id: wait.target_id };
    const id = world.id();
    world.backupTargets.push({ id, name: wait.name!, repository: `${wait.kind}:${wait.folder}`, kind: wait.kind!, signed_out: false, check_days: 0, check_load: false, last_check_at: 0, last_check_ok_at: 0, created_at: world.now() });
    return { id, password: 'correct-horse-battery-staple-7741' };
  },
  runBackup({ world, params }) {
    return startJob(world, 'backup.run', `Back up ${find(world.sites, params.site_id).name}`, { siteId: Number(params.site_id), onDone: () => void snapshotsOf(world).unshift(snapshot(world.id().toString(16).padStart(16, 'a'), new Date().toISOString(), 514)) });
  },
  browseBackup({ world, params, query }) {
    const snapshot = query.get('snapshot');
    if (snapshot && !listAt(world, params.site_id, query.get('place')).some(({ id }) => id === snapshot)) throw new MockError(404, 'not_found', 'This backup does not exist.');
    const entry = (name: string, dir: boolean, size = 0) => ({ name, dir, link: false, size, modified: world.now() - 86_400 });
    const folders: Record<string, ReturnType<typeof entry>[]> = { '.': [entry('public', true), entry('composer.json', false, 80)], public: [entry('index.php', false, 25), entry('lost.css', false, 7)] };
    const entries = folders[query.get('path') || '.'];
    if (!entries) throw new MockError(404, 'not_found', 'This folder is not in the backup.');
    return { entries, next: 0 };
  },
  setBackupNote({ world, body }) {
    marksOf(world).set(body.id, { ...marksOf(world).get(body.id), note: body.note });
  },
  setBackupKeep({ world, params, body }) {
    return startJob(world, 'backup.keep', body.keep ? 'Keep a backup' : 'Release a kept backup', { siteId: Number(params.site_id), onDone: () => void marksOf(world).set(body.id, { ...marksOf(world).get(body.id), kept: body.keep }) });
  },
  restoreBackup({ world, params, body }) {
    if (!listAt(world, params.site_id, body.place).some(({ id }) => id === body.snapshot)) throw new MockError(400, 'invalid', 'Choose a snapshot from the list.', 'snapshot');
    const job = startJob(world, 'backup.restore', `Restore a backup of ${find(world.sites, params.site_id).name}`, {
      siteId: Number(params.site_id),
      onDone: () => body.in_place || (unpackCopy(world, params.site_id!, `.restore-${body.snapshot.slice(0, 8)}`), Object.assign(find(world.jobs, job.job_id), { folder: `.restore-${body.snapshot.slice(0, 8)}`, result: 'The backup is unpacked in the site’s files. The panel removes it after 7 days.' })),
    });
    return job;
  },
  setBackupCheck: ({ world, params, body }) => void Object.assign(find(world.backupTargets, params.id), { check_days: body.days, ...(body.load !== undefined && { check_load: body.load }) }),
  runBackupCheck({ world, params }) {
    const target = find(world.backupTargets, params.id);
    target.last_check_at = world.now();
    return startJob(world, 'backup.check', `Check the backups at ${target.name}`, { onDone: () => void (target.last_check_ok_at = world.now()) });
  },
  deleteBackupTarget({ world, params }) {
    if (world.backupPlan.enabled && world.backupPlan.target_id === Number(params.id)) throw new MockError(409, 'in_use', 'Sites that still back up to this target: 1. Choose another target for them or switch their backups off first.');
    drop(world.backupTargets, params.id);
  },
} satisfies Record<string, Handler>;
