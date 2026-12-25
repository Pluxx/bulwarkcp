<script lang="ts" generics="Id extends string">
  import type { IconName } from './icons.ts';
  import Icon from './Icon.svelte';

  type Item = { id: Id; label: string; icon?: IconName; count?: number; href?: string };
  type Props = {
    label: string;
    items: Item[];
    /** Open tab. Without hrefs, bind it and give the panel id="{panel}" role="tabpanel". */
    current: Id;
    panel?: string;
  };
  let { label, items, current = $bindable(), panel }: Props = $props();
  const links = $derived(items.some((item) => item.href));
  let list = $state<HTMLElement>();

  /** On narrow screens the open tab may lie outside of the row. */
  function reveal(row: HTMLElement) {
    if (current) centre(row);
    if (document.fonts.status === 'loading') void document.fonts.ready.then(() => centre(row)); // the tabs change their width
  }
  function centre(row: HTMLElement) {
    const tab = row.querySelector<HTMLElement>('[aria-current="page"], [aria-selected="true"]');
    if (tab) row.scrollLeft += tab.getBoundingClientRect().left - row.getBoundingClientRect().left - (row.clientWidth - tab.offsetWidth) / 2;
  }

  function move(event: KeyboardEvent) {
    const step = { ArrowRight: 1, ArrowLeft: -1, Home: -Infinity, End: Infinity }[event.key];
    if (step === undefined) return;
    event.preventDefault();
    const at = items.findIndex((item) => item.id === current);
    const next = Math.abs(step) === 1 ? (at + step + items.length) % items.length : step < 0 ? 0 : items.length - 1;
    current = items[next]!.id;
    (list?.children[next] as HTMLElement | undefined)?.focus();
  }
</script>

{#snippet content(item: Item)}
  {#if item.icon}<Icon name={item.icon} />{/if}{item.label}{#if item.count !== undefined}<span class="text-xs font-normal text-subtle">{item.count}</span>{/if}
{/snippet}

<div class="overflow-x-auto overflow-y-hidden px-1.5 sm:px-3 [scrollbar-width:none] [&::-webkit-scrollbar]:hidden" {@attach reveal}>
  {#if links}
    <nav aria-label={label} class="tabs">
      {#each items as item (item.id)}
        <a class="tab" href={item.href} aria-current={item.id === current ? 'page' : undefined}>{@render content(item)}</a>
      {/each}
    </nav>
  {:else}
    <div role="tablist" tabindex="-1" aria-label={label} class="tabs" bind:this={list} onkeydown={move}>
      {#each items as item (item.id)}
        <button type="button" role="tab" class="tab" aria-selected={item.id === current} aria-controls={item.id === current ? panel : undefined} tabindex={item.id === current ? 0 : -1} onclick={() => (current = item.id)}>
          {@render content(item)}
        </button>
      {/each}
    </div>
  {/if}
</div>
