import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import type { Columns } from '#lib/features/monitoring/series.ts';
import { keys } from '#lib/keys.ts';

export type SiteRequests = Schemas['SiteRequests'];
/** Hours that can be shown. */
export const RANGES = [1, 24, 168, 720, 2160] as const;
/** Longer ranges have steps of an hour and more: nothing to see from one minute to the next. */
export const isRecent = (hours: number) => hours <= 24;

/** `domain` undefined: all of them; empty: names the site doesn't list. */
export const requestsOptions = (id: number, hours: number, domain: string | undefined) => ({
  queryKey: keys.sites.sub(id, 'requests', hours, domain ?? null),
  queryFn: ({ signal }: { signal: AbortSignal }) => ok(api.GET('/sites/{site_id}/requests', { params: { path: { site_id: id }, query: { hours, ...(domain !== undefined && { domain }) } }, signal })),
  gcTime: 30_000,
});
export const trafficOptions = (id: number, hours: number) => ({
  queryKey: keys.sites.sub(id, 'traffic', hours),
  queryFn: () => ok(api.GET('/sites/{site_id}/traffic', { params: { path: { site_id: id }, query: { hours, only_paths: true } } })),
});

const COUNTS = ['s2xx', 's3xx', 's4xx', 's5xx', 'bytes'] as const;

/**
 * The answer as columns with every step: one without requests counts 0 and has no answer time. The step that still runs would look
 * like a drop at the end, so it is left out, unless nothing else is there yet.
 */
export function fillSteps({ since, until, step, points }: Pick<SiteRequests, 'since' | 'until' | 'step' | 'points'>): Columns {
  const at = Array.from({ length: Math.max(0, Math.ceil((until - since) / step)) }, (_, i) => since + i * step);
  const running = at.at(-1);
  if (running !== undefined && running + step > until && points.some((point) => point.at < running)) at.pop();
  const known = new Map(points.map((point) => [point.at, point]));
  return {
    at,
    series: {
      ...Object.fromEntries(COUNTS.map((name) => [name, at.map((time) => known.get(time)?.[name] ?? 0)])),
      avg_ms: at.map((time) => (known.get(time)?.requests ? known.get(time)!.avg_ms : null)),
    },
  };
}
