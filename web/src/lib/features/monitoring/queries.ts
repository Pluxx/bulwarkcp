import { api, ok } from '#lib/api/client.ts';
import { keys } from '#lib/keys.ts';

export const RANGES = [1, 6, 24, 168, 720] as const;
export type Range = (typeof RANGES)[number];

export const catalogOptions = () => ({ queryKey: keys.metrics.catalog, queryFn: () => ok(api.GET('/metrics/catalog')), staleTime: 10 * 60_000 });

export const trafficOptions = () => ({ queryKey: keys.metrics.traffic, queryFn: () => ok(api.GET('/metrics/traffic')), staleTime: 60_000 });

/** `ids` empty: everything that is recorded. */
export const historyOptions = (hours: number, ids: string[] = []) => ({
  queryKey: keys.metrics.history(hours, ids.join()),
  queryFn: ({ signal }: { signal: AbortSignal }) => ok(api.GET('/metrics', { params: { query: { hours, ...(ids.length && { ids: ids.join() }) } }, signal })),
  gcTime: 30_000,
});
