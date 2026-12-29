<script lang="ts" generics="Id extends string">
  import { untrack, type Snippet } from 'svelte';
  import { replaceState } from '$app/navigation';
  import { page } from '$app/state';
  import { arrive } from './motion.ts';

  type Props = {
    label: string;
    items: { id: Id; label: string }[];
    /** Open tab. It is also in the address, so that links, "Back" and a reload lead to it. */
    current?: Id;
    /** Its name there. */
    param?: string;
    children: Snippet<[Id]>;
  };
  /** Splits a long page into parts, of which one is shown. For the parts of a section with addresses of their own use Tabs. */
  let { label, items, current = $bindable(), param = 'tab', children }: Props = $props();
  const uid = $props.id();
  const shown = $derived(items.find(({ id }) => id === current) ?? items[0]);
  let list = $state<HTMLElement>();
  let first = true;
  /** The page itself already arrives with the first one. */
  function show(panel: HTMLElement) {
    void shown?.id;
    if (!first) arrive(panel);
    first = false;
  }

  $effect.pre(() => {
    const asked = page.url.searchParams.get(param);
    untrack(() => (current = items.find(({ id }) => id === asked)?.id ?? current));
  });
  // Also when the page itself opens another one, for example because of an error there.
  $effect(() => {
    const id = shown?.id;
    untrack(() => {
      const url = new URL(location.href);
      if (!id || (url.searchParams.get(param) ?? items[0]!.id) === id) return;
      url.searchParams.set(param, id);
      replaceState(url, page.state);
    });
  });

  function move(event: KeyboardEvent) {
    const at = items.findIndex(({ id }) => id === shown?.id);
    const next = { ArrowRight: (at + 1) % items.length, ArrowLeft: (at - 1 + items.length) % items.length, Home: 0, End: items.length - 1 }[event.key];
    if (next === undefined) return;
    event.preventDefault();
    current = items[next]!.id;
    (list?.children[next] as HTMLElement | undefined)?.focus();
  }
</script>

{#if shown}
  <div role="tablist" tabindex="-1" aria-label={label} class="segmented justify-self-start" bind:this={list} onkeydown={move}>
    {#each items as item (item.id)}
      {const selected = $derived(item.id === shown.id)}
      <button type="button" role="tab" id="{uid}-{item.id}" aria-selected={selected} aria-controls={selected ? `${uid}-panel` : undefined} tabindex={selected ? 0 : -1} onclick={() => (current = item.id)}>{item.label}</button>
    {/each}
  </div>
  <div role="tabpanel" id="{uid}-panel" aria-labelledby="{uid}-{shown.id}" class="grid gap-4" {@attach show}>{@render children(shown.id)}</div>
{/if}
