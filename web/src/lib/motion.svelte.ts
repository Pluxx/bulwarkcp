const KEY = 'bcp.motion';
const reduce = matchMedia('(prefers-reduced-motion: reduce)');

function stored(): 'on' | 'off' | undefined {
  try {
    const value = localStorage.getItem(KEY);
    return value === 'on' || value === 'off' ? value : undefined;
  } catch {
    return undefined;
  }
}

/** Animations follow the system until someone chooses here. A desktop switches them off for every program in a remote session, for example. */
class Motion {
  choice = $state(stored());
  #reduced = $state(reduce.matches);
  on = $derived(this.choice ? this.choice === 'on' : !this.#reduced);

  constructor() {
    reduce.addEventListener('change', ({ matches }) => {
      this.#reduced = matches;
      this.#show();
    });
    this.#show();
  }

  toggle(): void {
    const next = !this.on;
    this.choice = next === !this.#reduced ? undefined : next ? 'on' : 'off';
    this.#show();
    try {
      if (this.choice) localStorage.setItem(KEY, this.choice);
      else localStorage.removeItem(KEY);
    } catch {
      // storage blocked: the choice lasts until the page is closed
    }
  }

  #show(): void {
    document.documentElement.dataset.motion = this.on ? 'on' : 'off';
  }
}

export const motion = new Motion();
