<script lang="ts">
  import type { Snippet } from 'svelte';
  import { Floating } from './floating.svelte.ts';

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
  const floating = new Floating(() => align);
</script>

<button bind:this={floating.button} type="button" class={classes} popovertarget={id} aria-expanded={floating.open} aria-controls={id} aria-label={label} data-tip={label}>{@render trigger()}</button>
<div
  {id}
  bind:this={floating.panel}
  aria-hidden={floating.filled && !floating.open ? 'true' : undefined}
  popover="auto"
  role="dialog"
  aria-label={label}
  class="popover menu overflow-auto"
  ontoggle={floating.toggle}
>
  {#if floating.filled}{@render children(() => floating.panel.hidePopover())}{/if}
</div>
