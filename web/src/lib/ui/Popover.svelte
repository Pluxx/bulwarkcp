<script lang="ts">
  import { flushSync, onDestroy, type Snippet } from 'svelte';
  import { afterClosing } from './motion.ts';
  import { keepPlaced } from './place.ts';

  type Props = {
    /** Name of the button, if its content is only an icon. */
    label?: string;
    class?: string;
    align?: 'start' | 'end';
    trigger: Snippet;
    children: Snippet<[() => void]>;
  };
  /** A button that opens a small panel. Escape and a click elsewhere close it. */
  let { label, class: classes = 'btn', align = 'end', trigger, children }: Props = $props();
  const id = $props.id();
  let button: HTMLButtonElement;
  let panel: HTMLElement;
  let open = $state(false);
  /** Stays true until the panel has faded out. */
  let filled = $state(false);
  let stop: (() => void) | undefined;
  onDestroy(() => stop?.());
</script>

<button bind:this={button} type="button" class={classes} popovertarget={id} aria-expanded={open} aria-controls={id} aria-label={label} title={label}>{@render trigger()}</button>
<div
  {id}
  bind:this={panel}
  aria-hidden={filled && !open ? 'true' : undefined}
  popover="auto"
  role="dialog"
  aria-label={label}
  class="popover menu overflow-auto"
  ontoggle={(event) => {
    open = event.newState === 'open';
    stop?.();
    stop = undefined;
    if (!open) return afterClosing(panel, () => (filled = false));
    filled = true;
    flushSync(); // the content decides the size
    stop = keepPlaced(panel, button, align);
  }}
>
  {#if filled}{@render children(() => panel.hidePopover())}{/if}
</div>
