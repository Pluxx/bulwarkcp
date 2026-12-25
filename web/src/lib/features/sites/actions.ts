import type { Schemas } from '#lib/api/types.ts';
import { api, ok } from '#lib/api/client.ts';
import { confirmAction } from '#lib/confirm.svelte.ts';
import { onEvent } from '#lib/events/index.svelte.ts';
import { messages } from '#lib/i18n/index.ts';
import { isOver, startJob } from '#lib/jobs.svelte.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';
import { allowed } from '#lib/session.svelte.ts';
import { attempt } from '#lib/attempt.ts';
import { toast, toastError } from '#lib/toast.svelte.ts';

const t = messages('sites.actions', {
  suspendTitle: 'Suspend {domain}?', suspendBody: 'Visitors see a notice that the site is not available, and its processes and scheduled commands stop. SFTP is closed. Files, databases and settings stay as they are.', suspend: 'Suspend site',
  trashTitle: 'Move {domain} to the trash?', trashBody: 'The site goes offline at once, and its scheduled commands and SFTP access stop. You can restore it for 7 days; after that its files and databases are deleted for good.', trash: 'Move to trash',
  purgeTitle: 'Delete {domain} for good?', purgeBody: 'The files, databases, settings, keys and scheduled commands of this site are deleted now. This cannot be undone.', purgeNamed: 'The files, settings, keys and scheduled commands of this site are deleted now, and so are its databases: {names}. This cannot be undone.', purge: 'Delete for good',
  cleared: 'Page cache cleared',
});

/** Starts a job and reports a refusal as a toast. True when the job was accepted. */
export async function run(call: Promise<Schemas['JobRef']>, options?: { log?: boolean }): Promise<boolean> {
  try {
    await startJob(call, options);
    return true;
  } catch (error) {
    toastError(error);
    return false;
  }
}

type Target = { id: number; name: string; domain: string };
const at = (id: number) => ({ params: { path: { site_id: id } } });

/** Settings are stored at once, before their job has finished. */
export const refreshSite = (id: number) => queryClient.invalidateQueries({ queryKey: keys.sites.one(id) });
/** Not every job of a site announces what it changed: files, keys and deploys show up once it is over. Returns the end of that. */
export const refreshAfterJobs = (id: number) => onEvent('job', ({ data, site_id }) => {
  if ((data.site_id ?? site_id) === id && isOver(data.state)) void refreshSite(id);
});

export const restart = (id: number) => run(ok(api.POST('/sites/{site_id}/restart', at(id))));
export const resume = (id: number) => run(ok(api.POST('/sites/{site_id}/resume', at(id))));
export const scan = (id: number) => run(ok(api.POST('/sites/{site_id}/scan', at(id))), { log: true });
export const backUp = (id: number) => run(ok(api.POST('/sites/{site_id}/backups', at(id))), { log: true });
export async function clearPageCache(id: number): Promise<void> {
  if (await attempt(() => ok(api.POST('/sites/{site_id}/page-cache/clear', at(id))))) toast(t('cleared'), { type: 'success' });
}
/** For a WordPress that came from another server: from then on the panel looks after its updates. */
export const findWordPress = (id: number) => run(ok(api.POST('/sites/{site_id}/wordpress/updates', { ...at(id), body: { install: 'none' } })), { log: true });
export const restore = (id: number) => run(ok(api.POST('/sites/{site_id}/restore', at(id))));

export async function suspend({ id, domain }: Target): Promise<void> {
  if (await confirmAction({ title: t('suspendTitle', { domain }), body: t('suspendBody'), action: t('suspend'), danger: true })) await run(ok(api.POST('/sites/{site_id}/suspend', at(id))));
}
export async function moveToTrash({ id, domain }: Target): Promise<void> {
  if (await confirmAction({ title: t('trashTitle', { domain }), body: t('trashBody'), action: t('trash'), danger: true })) await run(ok(api.DELETE('/sites/{site_id}', at(id))));
}
/** Names for the question; empty when they can't be told, which the general text covers. */
async function databaseNames(site: number): Promise<string> {
  if (!allowed('listDatabases')) return '';
  try {
    const rows = await queryClient.fetchQuery({ queryKey: keys.databases.list({ site }), queryFn: () => ok(api.GET('/databases', { params: { query: { site_id: site } } })) });
    return rows.map((row) => row.name).join(', ');
  } catch {
    return '';
  }
}
export async function purge({ id, name, domain }: Target): Promise<void> {
  const names = await databaseNames(id);
  if (await confirmAction({ title: t('purgeTitle', { domain }), body: names ? t('purgeNamed', { names }) : t('purgeBody'), action: t('purge'), danger: true, typed: name })) await run(ok(api.POST('/sites/{site_id}/purge', at(id))));
}
