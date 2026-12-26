import { createQuery } from '@tanstack/svelte-query';
import { api, ok } from './api/client.ts';
import { keys } from './keys.ts';
import { allowed } from './session.svelte.ts';

/** Time zone of the server; undefined while it is unknown and for people who may not ask. Call it while a component is set up. */
export function serverZone(): { readonly current: string | undefined } {
  const query = createQuery(() => ({ queryKey: keys.system.time, queryFn: () => ok(api.GET('/system/time')), enabled: allowed('getTime') }));
  return { get current() { return query.data?.zone; } };
}
