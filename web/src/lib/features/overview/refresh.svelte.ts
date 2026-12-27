const KEY = 'bcp.refresh';
/** Seconds between two updates of the overview; 0 is off. */
export const PACES = [1, 3, 5, 10, 0] as const;
export type Pace = (typeof PACES)[number];
const USUAL: Pace = 3;

function stored(): Pace {
  try {
    const value = localStorage.getItem(KEY);
    return PACES.find((pace) => String(pace) === value) ?? USUAL;
  } catch {
    return USUAL;
  }
}

class Refresh {
  every = $state<Pace>(stored());

  set(every: Pace): void {
    this.every = every;
    try {
      localStorage.setItem(KEY, String(every));
    } catch {
      // storage blocked: the choice lasts until the page is closed
    }
  }
}
export const refresh = new Refresh();
