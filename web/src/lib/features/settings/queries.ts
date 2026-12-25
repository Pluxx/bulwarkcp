import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { startJob } from '#lib/jobs.svelte.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';
import { refreshSession } from '#lib/session.svelte.ts';

export type Settings = Schemas['PanelSettings'];
export const settingsOptions = () => ({ queryKey: keys.settings, queryFn: () => ok(api.GET('/settings')) });

/** The API replaces all settings at once, so every form sends the others as they are. Opens and returns the job that sets up a new address. */
export async function saveSettings(change: Partial<Settings>): Promise<number | undefined> {
  const current = await queryClient.fetchQuery({ ...settingsOptions(), staleTime: 0 });
  const { job_id } = await ok(api.PUT('/settings', { body: { ...current, ...change } }));
  await Promise.all([queryClient.invalidateQueries({ queryKey: keys.settings }), queryClient.invalidateQueries({ queryKey: keys.security }), ('languages' in change || 'confirm_actions' in change) && refreshSession()]);
  return job_id === undefined ? undefined : startJob(Promise.resolve({ job_id }));
}
