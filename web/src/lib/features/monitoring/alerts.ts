import type { Schemas } from '#lib/api/types.ts';
import { api, ok } from '#lib/api/client.ts';
import { localPath } from '#lib/guard.ts';
import { keys } from '#lib/keys.ts';
import { mayOpen } from '#lib/shell/nav.ts';

export type Alert = Schemas['Alert'];
export const alertsOptions = (open: boolean) => ({
  queryKey: keys.alerts.list(open),
  queryFn: () => ok(api.GET('/alerts', { params: { query: { open } } })),
});

const PAGE = '/monitoring/alerts';
/** The row of an open alert on the page that shows its whole text. */
export const alertPlace = (id: number) => (mayOpen(PAGE) ? `${PAGE}#alert-${id}` : undefined);

/** Where a person can do something about it: the page the server names, else the site. */
export function alertHref({ page, site_id }: Pick<Alert, 'page' | 'site_id'>): string | undefined {
  if (page && localPath(page) === page && mayOpen(page)) return page;
  return site_id ? `/sites/${site_id}` : undefined;
}
