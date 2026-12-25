import { createContext } from 'svelte';
import type { Attachment } from 'svelte/attachments';
import { api, ok } from '#lib/api/client.ts';
import { keys } from '#lib/keys.ts';
import { queryClient } from '#lib/query.ts';

/** Id of the site whose files are shown, set by SiteFiles. */
export const [siteId, setSiteId] = createContext<number>();

export const folderKey = (site: number, folder: string) => keys.sites.sub(site, 'files', folder);
/** The answer carries its folder: while the next one loads the old list stays, and its entries must keep their paths. */
export const folderOptions = (site: number, folder: string) => ({
  queryKey: folderKey(site, folder),
  queryFn: async ({ signal }: { signal: AbortSignal }) => ({ folder, ...(await ok(api.GET('/sites/{site_id}/files', { params: { path: { site_id: site }, query: { path: folder } }, signal }))) }),
  staleTime: 5000,
});

/** Somebody who only passes over a link does not stay this long, in milliseconds. */
const RESTS = 120;

/**
 * Reads a folder ahead while the pointer or the keyboard rests on its link (data-folder). Every listing is a process on the server,
 * so there is one at a time, it stops when the link is left, and what was read a minute ago is good enough until it is opened.
 */
export function readAhead(site: number): Attachment<HTMLElement> {
  let link: HTMLElement | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let reading: string | undefined;

  function stop() {
    clearTimeout(timer);
    link = undefined;
    if (reading === undefined) return;
    const queryKey = folderKey(site, reading);
    reading = undefined;
    // Once it is open the page itself waits for the answer.
    if (!queryClient.getQueryCache().find({ queryKey, exact: true })?.isActive()) void queryClient.cancelQueries({ queryKey, exact: true });
  }
  function start(target: EventTarget | null) {
    const next = target instanceof Element ? (target.closest<HTMLElement>('[data-folder]') ?? undefined) : undefined;
    if (next === link) return;
    stop();
    if (!next) return;
    link = next;
    timer = setTimeout(() => {
      reading = next.dataset.folder!;
      void queryClient.prefetchQuery({ ...folderOptions(site, reading), staleTime: 60_000, retry: false });
    }, RESTS);
  }
  const over = (event: PointerEvent) => event.pointerType !== 'touch' && start(event.target);
  const focus = ({ target }: FocusEvent) => target instanceof Element && target.matches(':focus-visible') && start(target);

  return (area) => {
    area.addEventListener('pointerover', over);
    area.addEventListener('pointerleave', stop);
    area.addEventListener('focusin', focus);
    area.addEventListener('focusout', stop);
    return () => {
      stop();
      area.removeEventListener('pointerover', over);
      area.removeEventListener('pointerleave', stop);
      area.removeEventListener('focusin', focus);
      area.removeEventListener('focusout', stop);
    };
  };
}
