import { goto } from '$app/navigation';
import { jobsPanel } from '#lib/jobs.svelte.ts';
import { navigation, type NavItem } from './nav.ts';

/** The second key after "g". */
export const PAGE_KEYS: Partial<Record<NavItem['id'], string>> = {
  overview: 'o', sites: 's', files: 'f', docker: 'd', databases: 'q', certificates: 'c', backups: 'b', firewall: 'w', terminal: 't', coding: 'a', security: 'x', monitoring: 'm', system: 'y', settings: 'e',
};
const STORE = 'bcp.shortcuts';
/** How long "g" waits for its second key. */
const PATIENCE = 1500;
/** Here letters are text, or belong to a widget. */
const TYPING = 'input, textarea, select, dialog, [contenteditable="true"], [role="menu"], [role="listbox"], [role="application"], .xterm';

const read = () => {
  try {
    return localStorage.getItem(STORE) !== 'off';
  } catch {
    return true;
  }
};

class Shortcuts {
  help = $state(false);
  /** Single letters must be possible to turn off (WCAG 2.1.4): speech input and slips of the hand press them, too. */
  on = $state(read());
  #waits = -Infinity;

  set(on: boolean): void {
    this.on = on;
    try {
      localStorage.setItem(STORE, on ? 'on' : 'off');
    } catch {
      // storage blocked: lasts until the page is closed
    }
  }

  /** For a key that no field and no other shortcut took. */
  press(event: KeyboardEvent, search: () => void): void {
    if (!this.on || event.defaultPrevented || event.ctrlKey || event.metaKey || event.altKey || event.repeat || event.isComposing) return;
    if ((event.target instanceof Element && event.target.closest(TYPING)) || document.querySelector('dialog[open]')) return;
    // On a keyboard for Cyrillic or Greek, for example, the place of the key counts.
    const place = /^Key([A-Z])$/.exec(event.code)?.[1];
    const key = (place && !/^[\x20-\x7e]$/.test(event.key) ? place : event.key).toLowerCase();
    const afterG = event.timeStamp - this.#waits < PATIENCE;
    this.#waits = -Infinity;
    const act = afterG ? this.#page(key) : { g: () => (this.#waits = event.timeStamp), '/': search, '?': () => (this.help = true), j: () => (jobsPanel.open ? jobsPanel.close() : jobsPanel.show()) }[key];
    if (!act) return;
    event.preventDefault();
    act();
  }

  #page(key: string): (() => void) | undefined {
    const item = navigation().flatMap(({ items }) => items).find(({ id }) => PAGE_KEYS[id] === key);
    return item && (() => void goto(item.href));
  }
}
export const shortcuts = new Shortcuts();
