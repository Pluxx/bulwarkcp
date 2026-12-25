import { api, ok } from '#lib/api/client.ts';
import { keys } from '#lib/keys.ts';

export const sitesOptions = (trashed = false) => ({
  queryKey: keys.sites.list(trashed),
  queryFn: () => ok(api.GET('/sites', { params: { query: { trashed } } })),
});
