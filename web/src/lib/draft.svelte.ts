import { untrack } from 'svelte';

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

/** The entries of `after` that differ from `before`: what the person changed, without what they only saw. */
export const changes = <T extends object>(before: T, after: T): Partial<T> =>
  Object.fromEntries(Object.entries(after).filter(([key, value]) => !same(value, before[key as keyof T]))) as Partial<T>;

/**
 * The input of a form that follows the server until somebody edits it: `$effect.pre(() => draft.follow(inputOf(data)))`.
 * After that `elsewhere` tells that the server has something newer, which saving would overwrite.
 */
export class Draft<T extends object> {
  value = $state() as T;
  #base = $state.raw() as T;
  #latest = $state.raw() as T;
  dirty = $derived(!same(this.value, this.#base));
  elsewhere = $derived(this.dirty && !same(this.#latest, this.#base));

  constructor(fresh: T) {
    this.#latest = fresh;
    this.reset();
  }

  follow(fresh: T): void {
    untrack(() => {
      const { dirty } = this;
      this.#latest = fresh;
      if (!dirty) this.reset();
    });
  }

  /** Takes what the server has. */
  reset(): void {
    this.#base = this.#latest;
    this.value = structuredClone(this.#latest);
  }

  /** What the form started from. */
  get base(): T {
    return this.#base;
  }

  /** This is stored now. What was typed while it was sent still counts as a change. */
  saved(sent = $state.snapshot(this.value) as T): void {
    this.#base = this.#latest = sent;
  }

  /** A value that always follows the server, also while the rest is edited. */
  adopt<K extends keyof T>(key: K, value: T[K]): void {
    this.value[key] = value;
    this.#base = { ...this.#base, [key]: value };
  }
}

type Variable = { name: string; value: string; stored: boolean };

/** Variables after `sent` was stored: their values are gone from the page, those typed meanwhile stay. */
export function afterSaving(now: Variable[], sent: Variable[]): Variable[] {
  const wasSent = (row: Variable) => sent.some(({ name, value }) => name === row.name && value === row.value);
  return now.filter((row) => row.name || !wasSent(row)).map((row) => (wasSent(row) ? { name: row.name, value: '', stored: true } : row));
}

/** For forms that keep `saved`, the JSON of what is stored: its new value. The draft follows while nobody has changed anything. */
export function takeFresh(draft: object, saved: string, fresh: object): string {
  if (JSON.stringify(draft) === saved) Object.assign(draft, fresh);
  return JSON.stringify(fresh);
}
