import { api, ok } from '#lib/api/client.ts';
import { attempt } from '#lib/attempt.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';

export const muteOptions = () => ({ queryKey: keys.mutes, queryFn: () => ok(api.GET('/alerts/mute')), refetchInterval: 60_000 });

export type Hours = 0 | 1 | 8 | 24;

/** Without a site: all alerts. */
export async function setMute(hours: Hours, siteId?: number) {
  await attempt(() => ok(siteId === undefined ? api.PUT('/alerts/mute', { body: { hours } }) : api.PUT('/sites/{site_id}/alert-mute', { params: { path: { site_id: siteId } }, body: { hours } })));
  await queryClient.invalidateQueries({ queryKey: keys.mutes });
}
