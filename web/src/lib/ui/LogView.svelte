<script lang="ts">
  import { tick, type Snippet } from 'svelte';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from './Icon.svelte';
  import { plain, severity } from './log.ts';
  import { visibleRange } from './rows.ts';

  const t = messages('ui.log', { filter: 'Filter lines', follow: 'Follow', end: 'To the end', empty: 'No lines yet', count: 'one line|{count} lines', noMatch: 'No line matches the filter' });
  type Props = { label: string; lines: readonly string[]; class?: string; toolbar?: boolean; /** False where the server searches already. */ filter?: boolean; live?: boolean; /** Lines break at the edge, for a log of a few hundred. */ wrap?: boolean; /** Instead of "No lines yet". */ empty?: string; actions?: Snippet<[readonly string[]]> };
  /** Log of any length: draws only what is visible, sticks to the end while "Follow" is on. `actions` gets the shown lines. A log that doesn't grow by itself isn't `live`: it has only a way to the end. */
  let { label, lines, class: classes = 'h-80', toolbar = true, filter = true, live = true, wrap = false, empty, actions }: Props = $props();

  const LINE = 20;
  let query = $state('');
  let follow = $state(true);
  let scrollTop = $state(0);
  let viewport = $state(0);
  let box = $state<HTMLElement>();

  const shown = $derived(query ? lines.filter((line) => line.toLowerCase().includes(query.toLowerCase())) : lines);
  const range = $derived(wrap ? { from: 0, to: shown.length } : visibleRange(scrollTop, viewport, LINE, shown.length, 20));

  $effect(() => {
    void shown.length;
    if (follow && box) void tick().then(() => box?.scrollTo({ top: box.scrollHeight }));
  });

  function onscroll() {
    if (!box) return;
    scrollTop = box.scrollTop;
    follow = box.scrollHeight - box.scrollTop - box.clientHeight < LINE;
  }
</script>

<div class="card flex min-h-0 flex-col {classes}">
  {#if toolbar}
    <div class="flex flex-wrap items-center gap-2 border-b border-border p-2">
      {#if filter}<input type="search" class="input input-sm max-w-56" placeholder={t('filter')} aria-label={t('filter')} bind:value={query} />{/if}
      <span class="text-xs text-subtle max-sm:sr-only">{t('count', { count: shown.length })}</span>
      <span class="ms-auto"></span>
      {@render actions?.(shown)}
      <button
        type="button"
        class="btn btn-ghost btn-sm"
        aria-pressed={live ? follow : undefined}
        onclick={() => {
          follow = !live || !follow;
          if (follow) box?.scrollTo({ top: box.scrollHeight });
        }}><Icon name="arrow-down" />{t(live ? 'follow' : 'end')}</button
      >
    </div>
  {/if}
  <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
  <div class="log min-h-0 flex-1 overflow-auto py-2 focus-visible:-outline-offset-2" role="region" aria-label={label} tabindex="0" bind:this={box} bind:clientHeight={viewport} {onscroll}>
    {#if shown.length === 0}
      <p class="px-3 text-subtle">{query ? t('noMatch') : (empty ?? t('empty'))}</p>
    {:else}
      <div style:height="{range.from * LINE}px"></div>
      {#each shown.slice(range.from, range.to) as line, i (range.from + i)}
        <div class="log-line {wrap ? 'is-wrapped' : ''} {severity(line) ? `is-${severity(line)}` : ''}">{plain(line)}</div>
      {/each}
      <div style:height="{(shown.length - range.to) * LINE}px"></div>
    {/if}
  </div>
</div>
