import { tick } from 'svelte';
import { motion } from './motion.svelte.ts';

export type ThemeChoice = 'light' | 'dark' | 'system';

const KEY = 'bcp.theme';
const systemDark = typeof matchMedia === 'undefined' ? undefined : matchMedia('(prefers-color-scheme: dark)');

function stored(): ThemeChoice {
  try {
    const value = localStorage.getItem(KEY);
    return value === 'light' || value === 'dark' ? value : 'system';
  } catch {
    return 'system';
  }
}

class Theme {
  choice = $state<ThemeChoice>(stored());
  #systemDark = $state(systemDark?.matches ?? false);
  /** What is on screen. */
  current = $derived<'light' | 'dark'>(this.choice === 'system' ? (this.#systemDark ? 'dark' : 'light') : this.choice);

  constructor() {
    systemDark?.addEventListener('change', (event) => {
      this.#change(() => (this.#systemDark = event.matches));
    });
  }

  set(choice: ThemeChoice): void {
    this.#change(() => (this.choice = choice));
    try {
      if (choice === 'system') localStorage.removeItem(KEY);
      else localStorage.setItem(KEY, choice);
    } catch {
      // storage blocked: the choice lasts until the page is closed
    }
  }

  /** The old page fades into the new one as a whole, charts included. A fade moves nothing, so "reduce motion" of the system keeps it. */
  #change(update: () => void): void {
    const root = document.documentElement;
    const apply = () => {
      update();
      root.dataset.theme = this.current;
      return tick();
    };
    if (!document.startViewTransition || motion.choice === 'off') return void apply();
    root.dataset.switching = '';
    const { ready, finished } = document.startViewTransition(apply);
    ready.catch(() => {}); // skipped, for example in a hidden tab: the theme has changed all the same
    void finished.catch(() => {}).then(() => delete root.dataset.switching);
  }
}

export const theme = new Theme();
