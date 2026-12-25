import { goto } from '$app/navigation';
import { api, ok } from '#lib/api/client.ts';
import type { Schemas } from '#lib/api/types.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';

export type KeptTerminal = Schemas['KeptTerminal'];

/** Terminals that were put aside: they run on the server until this browser session ends. */
export const keptOptions = () => ({ queryKey: keys.terminals, queryFn: () => ok(api.GET('/terminals')) });
export const refreshKept = () => queryClient.invalidateQueries({ queryKey: keys.terminals });

class Wanted {
  /** The one that the terminal page of its site takes back next. */
  current = $state.raw<KeptTerminal>();

  take(siteId: number): KeptTerminal | undefined {
    if (this.current?.site_id !== siteId) return undefined;
    const { current } = this;
    this.current = undefined;
    return current;
  }
}
export const wanted = new Wanted();

/** Where the terminal of a site opens: on the page of the site or on the one in the main menu. */
export const terminalPages = (site: number) => [`/sites/${site}/terminal`, `/terminal/${site}`];

export async function reopen(terminal: KeptTerminal): Promise<void> {
  wanted.current = terminal;
  const pages = terminalPages(terminal.site_id);
  if (!pages.includes(location.pathname)) await goto(pages[location.pathname.startsWith('/terminal') ? 1 : 0]!);
}

export async function end({ id, site_id }: KeptTerminal): Promise<void> {
  await ok(api.DELETE('/sites/{site_id}/terminal/{terminal}', { params: { path: { site_id, terminal: id } } })).finally(refreshKept);
}
