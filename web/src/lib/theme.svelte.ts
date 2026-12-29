import { tick } from 'svelte';
import { motion } from './motion.svelte.ts';

export type ThemeChoice = 'light' | 'dark' | 'system';

const KEY = 'bcp.theme';
/** Colour of the bar of a phone, the page background of each theme. Keep in step with static/theme.js. */
const BAR = { light: '#eff1f4', dark: '#0e1013' };
const paintBar = (shown: 'light' | 'dark') => document.querySelector('meta[name="theme-color"]')?.setAttribute('content', BAR[shown]);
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
    const button = document.activeElement;
    this.#change(() => (this.choice = choice), button && button !== document.body ? button.getBoundingClientRect() : undefined);
    try {
      if (choice === 'system') localStorage.removeItem(KEY);
      else localStorage.setItem(KEY, choice);
    } catch {
      // storage blocked: the choice lasts until the page is closed
    }
  }

  /** The new page spreads from the button that was used, charts included. With "reduce motion" of the system it fades, which moves nothing. */
  #change(update: () => void, from?: DOMRect): void {
    const root = document.documentElement;
    const apply = () => {
      update();
      root.dataset.theme = this.current;
      paintBar(this.current);
      return tick();
    };
    if (!document.startViewTransition || motion.choice === 'off') return void apply();
    const spread = motion.on && from !== undefined;
    root.dataset.switching = spread ? 'spread' : '';
    const { ready, finished } = document.startViewTransition(apply);
    const show = () => {
      if (!spread) return;
      const x = from.x + from.width / 2;
      const y = from.y + from.height / 2;
      const far = Math.hypot(Math.max(x, innerWidth - x), Math.max(y, innerHeight - y));
      root.animate({ clipPath: [`circle(0 at ${x}px ${y}px)`, `circle(${far}px at ${x}px ${y}px)`] }, { duration: 900, easing: 'cubic-bezier(.4, 0, .2, 1)', pseudoElement: '::view-transition-new(root)' });
    };
    ready.then(show, () => {}); // skipped, for example in a hidden tab: the theme has changed all the same
    void finished.catch(() => {}).then(() => delete root.dataset.switching);
  }
}

export const theme = new Theme();
