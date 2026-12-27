import { flushSync, onDestroy } from 'svelte';
import { afterClosing } from './motion.ts';
import { keepPlaced } from './place.ts';

/** A button and its popover. `<button bind:this={floating.button}> <div popover="auto" bind:this={floating.panel} ontoggle={floating.toggle}>{#if floating.filled}` */
export class Floating {
  button!: HTMLButtonElement;
  panel!: HTMLElement;
  open = $state(false);
  /** Stays true until the panel has faded out. */
  filled = $state(false);
  readonly #align: () => 'start' | 'end';
  #stop: (() => void) | undefined;

  constructor(align: () => 'start' | 'end') {
    this.#align = align;
    onDestroy(() => this.#stop?.());
  }

  toggle = ({ newState }: ToggleEvent): void => {
    this.open = newState === 'open';
    this.#stop?.();
    this.#stop = undefined;
    if (!this.open) return afterClosing(this.panel, () => (this.filled = false));
    this.filled = true;
    flushSync(); // the content decides the size
    this.#stop = keepPlaced(this.panel, this.button, this.#align());
  };
}
