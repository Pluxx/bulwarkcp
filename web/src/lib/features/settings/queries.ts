import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { startJob } from '#lib/jobs.svelte.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';
import { ensureIdentity, refreshSession } from '#lib/session.svelte.ts';

export type Settings = Schemas['PanelSettings'];
export const settingsOptions = () => ({ queryKey: keys.settings, queryFn: () => ok(api.GET('/settings')) });
export const entranceOptions = () => ({ queryKey: keys.entrance, queryFn: () => ok(api.GET('/settings/entrance')) });

/** The API replaces all settings at once, so every form sends the others as they are. `onsaved` runs before the new
 * settings are read. Opens and returns the job that sets up a new address. */
export async function saveSettings(change: Partial<Settings>, onsaved?: () => void): Promise<number | undefined> {
  await ensureIdentity(); // the question can take minutes, so it comes before reading
  const current = await queryClient.fetchQuery({ ...settingsOptions(), staleTime: 0 });
  const { job_id } = await ok(api.PUT('/settings', { body: { ...current, ...change } }));
  onsaved?.();
  await Promise.all([queryClient.invalidateQueries({ queryKey: keys.settings }), queryClient.invalidateQueries({ queryKey: keys.security }), ['languages', 'confirm_actions', 'auto_certificates'].some((key) => key in change) && refreshSession()]);
  return job_id === undefined ? undefined : startJob(Promise.resolve({ job_id }));
}
