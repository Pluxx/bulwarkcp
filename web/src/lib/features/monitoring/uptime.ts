import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { keys } from '#lib/keys.ts';

/** Sites that could have a check and have none, as the server counts them. */
export const unwatched = (sites: readonly Schemas['SiteSummary'][], checks: readonly Schemas['UptimeCheck'][]) =>
  sites.filter(({ id, state }) => state !== 'suspended' && state !== 'trashed' && !checks.some((check) => check.site_id === id));

export const uptimeOptions = () => ({ queryKey: keys.uptime, queryFn: () => ok(api.GET('/uptime')) });

/** Offered distances between two checks, in seconds. A check with another one keeps it. */
const INTERVALS = [60, 300, 900, 3600, 21_600, 86_400];
export const intervalsWith = (current: number) => [...new Set([...INTERVALS, current])].sort((a, b) => a - b);
