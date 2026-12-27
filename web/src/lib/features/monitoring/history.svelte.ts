import { createQuery } from '@tanstack/svelte-query';
import { api, ok } from '#lib/api/client.ts';
import { onEvent } from '#lib/events/index.svelte.ts';
import { historyOptions } from './queries.ts';
import { appendSample, type Columns } from './series.ts';

/** Seconds shown in the live view. */
const LIVE_SPAN = 300;
/** The server sends live samples for 30 s after each request. */
const LIVE_RENEW = 25_000;

/** History outside the live view; samples only arrive while someone watches live. Hidden pages don't ask. */
const REFRESH = 60_000;

/** Live samples about every `every` seconds. Somebody else can want them more often, and all share one stream. */
export function onSample(every: number, handler: (at: number, values: Record<string, number>) => void): () => void {
  let latest = 0;
  return onEvent('metrics', ({ data: { at, values } }) => {
    if (at !== latest && at - latest < every - 1) return; // whole seconds: a sample can look one too early
    latest = at;
    handler(at, values);
  });
}

/**
 * Metrics for the charts: history of some hours, read again every minute, or, with `live`, the last five minutes with a
 * sample every `every` seconds. Values of sites arrive in events of their own and are merged. Call it while a component is set up.
 */
export function metricHistory(options: () => { hours: number; live?: boolean; every?: number; ids?: string[]; enabled?: boolean }) {
  const live = $derived(options().live ?? false);
  const every = $derived(options().every ?? 2);
  const ids = $derived(options().ids ?? []);
  const query = createQuery(() => ({
    ...historyOptions(live ? 1 : options().hours, ids), enabled: options().enabled ?? true,
    ...(!live && { refetchInterval: REFRESH, refetchOnWindowFocus: true }),
  }));
  // A query only reports the fields somebody has read. A page that looks at `error` first would miss data that arrives before it asks.
  $effect.pre(() => void query.data);
  let recent = $state.raw<Columns>();

  $effect(() => {
    if (!live) return;
    const pace = every;
    const ask = () => {
      if (!document.hidden) void ok(api.POST('/metrics/live', { params: { query: { every: pace } } })).catch(() => undefined);
    };
    ask();
    const timer = setInterval(ask, LIVE_RENEW);
    document.addEventListener('visibilitychange', ask);
    const wanted = new Set(ids);
    const off = onSample(pace, (at, values) => {
      if (query.isPending) return; // a line that starts without the history would hide it
      const own = wanted.size ? Object.fromEntries(Object.entries(values).filter(([id]) => wanted.has(id))) : values;
      if (Object.keys(own).length) recent = appendSample(recent ?? query.data ?? { at: [], series: {} }, at, own, LIVE_SPAN);
    });
    return () => {
      clearInterval(timer);
      document.removeEventListener('visibilitychange', ask);
      off();
      recent = undefined;
    };
  });

  return {
    query,
    get data(): Columns | undefined {
      return live ? (recent ?? query.data) : query.data;
    },
  };
}
