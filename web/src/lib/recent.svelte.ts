import { untrack } from 'svelte';

/** Sites and stacks this browser opened last. Only their numbers are kept: names come from the lists that the person may see. */
export type Recent = { kind: 'site' | 'stack'; id: number };

const STORE = 'bcp.recent';
const KEPT = 8;
const PATH = /^\/(sites|docker)\/(\d+)(?:\/|$)/;

function read(): Recent[] {
  try {
    const all: unknown = JSON.parse(localStorage.getItem(STORE) ?? '[]');
    return Array.isArray(all) ? all.filter((one): one is Recent => (one?.kind === 'site' || one?.kind === 'stack') && Number.isInteger(one.id)).slice(0, KEPT) : [];
  } catch {
    return [];
  }
}

class RecentlyOpened {
  list = $state.raw<Recent[]>(read());

  /** Takes note if the path belongs to a site or stack. */
  visit(path: string): void {
    const [, section, id] = PATH.exec(path) ?? [];
    if (!id) return;
    const opened: Recent = { kind: section === 'sites' ? 'site' : 'stack', id: Number(id) };
    const list = untrack(() => this.list);
    const [first] = list;
    if (first?.kind === opened.kind && first.id === opened.id) return;
    this.list = [opened, ...list.filter((one) => one.kind !== opened.kind || one.id !== opened.id)].slice(0, KEPT);
    try {
      localStorage.setItem(STORE, JSON.stringify(this.list));
    } catch {
      // storage blocked: lasts until the page is closed
    }
  }
}
export const recentlyOpened = new RecentlyOpened();
