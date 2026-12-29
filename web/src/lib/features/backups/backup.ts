import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { keys } from '#lib/keys.ts';

export type Target = Schemas['BackupTarget'];
export type Plan = Schemas['BackupPlan'];
export type SitePlan = Schemas['SiteBackupPlan'];
export type Snapshot = Schemas['Snapshot'];
export type Format = Schemas['BackupFormat'];
/** The two targets a plan can have. */
export type Place = 'first' | 'second';

export const targetsOptions = () => ({ queryKey: keys.backupTargets, queryFn: () => ok(api.GET('/backup-targets')) });
export const planOptions = (siteId: number) => ({ queryKey: keys.sites.sub(siteId, 'backup-plan'), queryFn: () => ok(api.GET('/sites/{site_id}/backup-plan', { params: { path: { site_id: siteId } } })) });
/** Every site with a schedule, in one request. */
export const plansOptions = () => ({ queryKey: keys.backupPlans, queryFn: () => ok(api.GET('/backup-plans')) });
/** The panel sets last_run_at when a run starts, so a run may simply still be going for a while. */
export const lastFailed = ({ last_run_at: run = 0, last_ok_at: good = 0 }: Pick<Plan, 'last_run_at' | 'last_ok_at'>, now = Date.now() / 1000) => run > good && now - run > 6 * 3600;
/** Only once it has worked: the time of the last run also counts runs from before there was a second target. */
export const secondFailed = ({ second_target_id: second, second_last_ok_at: good, last_run_at }: Plan, now?: number) => Boolean(second && good) && lastFailed({ last_run_at, last_ok_at: good }, now);
/** What needs attention first. */
export const PLAN_STATES = ['failed', 'second', 'none', 'off', 'never', 'good'] as const;
export type PlanState = (typeof PLAN_STATES)[number];
export function planState(plans: readonly SitePlan[], siteId: number): PlanState {
  const plan = plans.find((item) => item.site_id === siteId)?.plan;
  if (!plan) return 'none';
  if (!plan.enabled) return 'off';
  if (lastFailed(plan)) return 'failed';
  if (secondFailed(plan)) return 'second';
  return plan.last_ok_at ? 'good' : 'never';
}
/** The panel notes the start and the good end of a check. A start without an end is a fault, a cancelled check or one that still runs. */
export const checkState = ({ last_check_at: run, last_check_ok_at: good }: Pick<Target, 'last_check_at' | 'last_check_ok_at'>) => (run > good ? 'open' : good ? 'good' : 'never');
/** Choices for the time of a schedule. */
export const HOURS = Array.from({ length: 24 }, (_, value) => ({ value, label: `${String(value).padStart(2, '0')}:00` }));
/** Reads the target, which can take a while. */
export const snapshotsOptions = (siteId: number, place: Place) => ({ queryKey: keys.sites.sub(siteId, 'backups', place), queryFn: () => ok(api.GET('/sites/{site_id}/backups', { params: { path: { site_id: siteId }, query: { place } } })) });
export const zipUrl = (siteId: number, { id }: Snapshot, place: Place) => `/api/sites/${siteId}/backups/raw?${new URLSearchParams({ id, place })}`;

export type CloudKind = 'gdrive' | 'onedrive';
export const isCloud = (kind: string): kind is CloudKind => kind === 'gdrive' || kind === 'onedrive';
/** Has to be known before the sign-in starts; the same as in internal/cloudauth. */
export const MICROSOFT_REDIRECT = 'http://localhost:53682/';
/** Why a target can't take this format, like checkPlace and NeedsCloud on the server. `cloud` says whether that feature is on. */
export function refusal({ kind }: Target, format: Format, cloud: boolean): 'snapshotsOnly' | 'cloudOff' | undefined {
  if (format === 'zip' && (kind === 'rest' || kind === 'sftp')) return 'snapshotsOnly';
  return !cloud && (isCloud(kind) || (format === 'zip' && (kind === 's3' || kind === 'b2'))) ? 'cloudOff' : undefined;
}

type Credential = { name: string; secret?: boolean; optional?: boolean };
export type Kind = 's3' | 'sftp' | 'rest' | 'b2' | 'local';
/** Kinds of repositories with the credentials the server accepts for them. */
export const KINDS: Record<Kind, { example: string; prefix: string; credentials: Credential[] }> = {
  s3: { example: 'https://s3.eu-central-1.amazonaws.com/my-bucket', prefix: 's3:', credentials: [{ name: 'AWS_ACCESS_KEY_ID' }, { name: 'AWS_SECRET_ACCESS_KEY', secret: true }] },
  sftp: { example: 'u123456@u123456.your-storagebox.de:23/backups', prefix: 'sftp://', credentials: [{ name: 'SFTP_PASSWORD', secret: true, optional: true }] },
  b2: { example: 'my-bucket:server1', prefix: 'b2:', credentials: [{ name: 'B2_ACCOUNT_ID' }, { name: 'B2_ACCOUNT_KEY', secret: true }] },
  rest: { example: 'https://backup.example.net/server1/', prefix: 'rest:', credentials: [{ name: 'RESTIC_REST_USERNAME', optional: true }, { name: 'RESTIC_REST_PASSWORD', secret: true, optional: true }] },
  local: { example: 'main', prefix: 'local:', credentials: [] },
};
/** Accepts the address with or without its restic prefix. */
export const repositoryOf = (kind: Kind, address: string) => KINDS[kind].prefix + address.trim().replace(new RegExp(`^${KINDS[kind].prefix}`), '');

/** What to do with the password of ZIP files when the plan is saved. */
export type ZipMode = 'keep' | 'make' | 'own' | 'none';
/** Like ZipPassword in internal/agent/validate. */
export const isZipPassword = (text: string) => /^[ -~]{12,64}$/.test(text) && text.trim() === text;
export function zipPasswordOf(mode: ZipMode, password: string): Pick<Plan, 'zip_password' | 'generate_zip_password'> {
  if (mode === 'make') return { generate_zip_password: true };
  if (mode === 'own') return { zip_password: password };
  return mode === 'none' ? { zip_password: '' } : {};
}

/** Unix seconds of a snapshot. */
export const takenAt = ({ time }: Pick<Snapshot, 'time'>) => Math.floor(Date.parse(time) / 1000);
/** In the site's files; the finished job names it too. */
export const copyFolder = (snapshot: Snapshot) => `.restore-${snapshot.id.slice(0, 8)}`;

/** Text file for a password of backups: without it nobody can open them, so it says what it belongs to. */
export const passwordFile = (texts: { title: string; warning: string }, owner: string, password: string) =>
  [texts.title, '', owner, '', password, '', texts.warning, ''].join('\n');
