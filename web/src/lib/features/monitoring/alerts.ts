import type { Schemas } from '#lib/api/types.ts';
import { api, ok } from '#lib/api/client.ts';
import { attempt } from '#lib/attempt.ts';
import { localPath } from '#lib/guard.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';
import { mayOpen } from '#lib/shell/nav.ts';

export type Alert = Schemas['Alert'];
export const alertsOptions = (open: boolean) => ({
  queryKey: keys.alerts.list(open),
  queryFn: () => ok(api.GET('/alerts', { params: { query: { open } } })),
});

/** Shown at once; the server keeps it for this account. */
export async function markRead(alerts: Alert[]) {
  const ids = alerts.filter(({ read }) => !read).map(({ id }) => id).slice(0, 200);
  if (!ids.length) return;
  await queryClient.cancelQueries({ queryKey: keys.alerts.all });
  queryClient.setQueriesData<Alert[]>({ queryKey: keys.alerts.all }, (all) => all?.map((alert) => (ids.includes(alert.id) ? { ...alert, read: true } : alert)));
  await attempt(() => ok(api.POST('/alerts/read', { body: { ids } })));
  await queryClient.invalidateQueries({ queryKey: keys.alerts.all });
}

const PAGE = '/monitoring/alerts';
/** The row of an open alert on the page that shows its whole text. */
export const alertPlace = (id: number) => (mayOpen(PAGE) ? `${PAGE}#alert-${id}` : undefined);

/** Where a person can do something about it: the page the server names, else the site. */
export function alertHref({ page, site_id }: Pick<Alert, 'page' | 'site_id'>): string | undefined {
  if (page && localPath(page) === page && mayOpen(page)) return page;
  return site_id ? `/sites/${site_id}` : undefined;
}
