import { api, ApiError, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { attempt } from '#lib/attempt.ts';
import { confirmAction } from '#lib/confirm.svelte.ts';
import { run } from '#lib/features/sites/actions.ts';
import { messages } from '#lib/i18n/index.ts';
import { startJob } from '#lib/jobs.svelte.ts';
import { fieldOf, type AppDetails, type Release } from './app.ts';

const t = messages('apps.actions', {
  updateTitle: 'Update {name}?', updateBody: 'Visitors see a maintenance page until the new version has started. If a step fails, the version from before comes back, with its database.', updateSeamless: 'Visitors notice nothing of it. If a step fails, the version from before keeps running.', update: 'Update app',
  removeTitle: 'Delete release {number}?', removeBody: 'Its image is deleted, and nobody can go back to it. This cannot be undone.', removeBodyDump: 'Its image and its saved database are deleted, and nobody can go back to it. This cannot be undone.', remove: 'Delete release',
  stopTitle: 'Stop {name}?', stopBody: 'Nobody can use the app until you start it again. Data stays.', stop: 'Stop app',
});
const at = (id: number) => ({ params: { path: { site_id: id } } });

export const control = (siteId: number, action: Schemas['AppAction']['action']) => run(ok(api.POST('/sites/{site_id}/container-app/action', { ...at(siteId), body: { action } })));

export const updateQuestion = ({ app: { name }, pauses }: AppDetails) => ({ title: t('updateTitle', { name }), body: t(pauses ? 'updateBody' : 'updateSeamless'), action: t('update') });
/** `fresh`: without the cache of earlier builds. */
export const startUpdate = (siteId: number, fresh = false) => startJob(ok(api.POST('/sites/{site_id}/container-app/update', { ...at(siteId), ...(fresh && { body: { fresh } }) })), { log: true });
/** Asks first when visitors will notice it; the first build has none. */
export async function update(details: AppDetails): Promise<void> {
  if (details.pauses && details.app.release > 0 && !(await confirmAction(updateQuestion(details)))) return;
  await attempt(() => startUpdate(details.app.site_id));
}
export async function stop({ site_id: id, name }: AppDetails['app']): Promise<void> {
  if (await confirmAction({ title: t('stopTitle', { name }), body: t('stopBody'), action: t('stop') })) await control(id, 'stop');
}
export async function removeRelease({ site_id }: AppDetails['app'], { number, has_dump }: Release): Promise<void> {
  if (!(await confirmAction({ title: t('removeTitle', { number }), body: t(has_dump ? 'removeBodyDump' : 'removeBody'), action: t('remove'), danger: true }))) return;
  await run(ok(api.DELETE('/sites/{site_id}/container-app/releases/{number}', { params: { path: { site_id, number } } })));
}

/** Errors of the server, at the names that the form knows. */
export const atField = <T>(call: Promise<T>): Promise<T> => call.catch((error: unknown) => {
  if (error instanceof ApiError && error.field) throw new ApiError(error.status, error.code, error.message, fieldOf(error.field));
  throw error;
});
