<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from './Icon.svelte';

  type Props = {
    title: string; text?: string; actions?: Snippet; children: Snippet;
    /** Starts closed and opens with a click; `text` then says what is set inside. */
    folded?: boolean;
    /** Opens a folded one, e.g. because a field in it has an error. */
    reveal?: boolean;
  };
  let { title, text, actions, children, folded = false, reveal = false }: Props = $props();
  const id = $props.id();
  let opened = $state(false);
  const shown = $derived(opened || reveal);
  /** With an error inside it cannot be closed. */
  function ontoggle({ currentTarget: details }: ToggleEvent & { currentTarget: HTMLDetailsElement }) {
    if (reveal) details.open = true;
    opened = details.open;
  }
</script>

{#snippet head()}<div class="min-w-0 flex-1 basis-32"><h2 {id} class="text-[15px] font-semibold">{title}</h2>{#if text}<p class="text-xs text-muted">{text}</p>{/if}</div>{/snippet}

{#if folded}
  <details class="card" open={shown} {ontoggle}>
    <summary class="flex cursor-pointer list-none items-center gap-3 px-4 py-3.5 hover:bg-surface-2 focus-visible:-outline-offset-2 [&::-webkit-details-marker]:hidden">{@render head()}<Icon name={shown ? 'chevron-up' : 'chevron-down'} class="text-muted" /></summary>
    {#if shown}<div class="border-t border-border">{@render children()}</div>{/if}
  </details>
{:else}
  <section class="card" aria-labelledby={id}>
    <header class="flex flex-wrap items-center gap-x-3 gap-y-2 px-4 pt-3.5 pb-3 has-[+.p-4:not(.border-t)]:pb-0 has-[+.py-3:not(.border-t)]:pb-1">{@render head()}{@render actions?.()}</header>
    {@render children()}
  </section>
{/if}
