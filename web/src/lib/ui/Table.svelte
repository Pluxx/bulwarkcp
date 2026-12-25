<script lang="ts" module>
  import type { Snippet } from 'svelte';

  export type Column<T> = {
    key: string;
    label: string;
    /** For sorting and filtering, and the text of the cell when there is no `cell`. Leave out for buttons. */
    value?: (row: T) => string | number | boolean | null | undefined;
    cell?: Snippet<[T]>;
    /** Right-aligned digits. */
    num?: boolean;
    sortable?: boolean;
    /** Hide below this width; keep what identifies a row. */
    from?: 'sm' | 'md' | 'lg' | 'xl';
    /** The label is only for screen readers (a column of buttons). */
    quiet?: boolean;
  };
</script>

<script lang="ts" generics="T">
  import { tick } from 'svelte';
  import { messages } from '#lib/i18n/index.ts';
  import EmptyState from './EmptyState.svelte';
  import Icon from './Icon.svelte';
  import { filterRows, sortRows, visibleRange, type SortOrder } from './rows.ts';

  const t = messages('ui.table', { noMatch: 'Nothing matches the filter', shown: '{shown} of {total}', choose: 'Choose', all: 'Choose all shown', one: 'Choose {name}' });
  type Props = {
    /** Name of the table for screen readers. */
    label: string;
    rows: readonly T[];
    columns: Column<T>[];
    key: (row: T) => string | number;
    sort?: SortOrder;
    /** Shows a filter box with this placeholder. */
    filter?: string;
    toolbar?: Snippet;
    /** Rows can be chosen: their keys, and the name of a row for its check box. */
    chosen?: (string | number)[];
    nameOf?: (row: T) => string;
    empty?: Snippet;
  };
  let { label, rows, columns, key, sort = $bindable(), filter, toolbar, chosen = $bindable(), nameOf, empty }: Props = $props();

  /** Above this many rows only the visible ones are drawn. */
  const VIRTUAL_FROM = 200;
  const HIDE = { sm: 'max-sm:hidden', md: 'max-md:hidden', lg: 'max-lg:hidden', xl: 'max-xl:hidden' };

  let query = $state('');
  let scrollTop = $state(0);
  let viewport = $state(0);
  let rowHeight = $state(36);
  const shown = $derived.by(() => {
    const found = filter ? filterRows(rows, (row) => columns.map((column) => column.value?.(row)), query) : rows;
    const by = columns.find((column) => column.key === sort?.key)?.value;
    return by ? sortRows(found, by, sort!.down) : found;
  });
  const virtual = $derived(shown.length > VIRTUAL_FROM);
  const range = $derived(virtual ? visibleRange(scrollTop, viewport, rowHeight, shown.length) : { from: 0, to: shown.length });

  const choosing = $derived(chosen !== undefined && nameOf !== undefined);
  const width = $derived(columns.length + Number(choosing));
  const picked = $derived(new Set(chosen));
  const pickedHere = $derived(shown.reduce((sum, row) => sum + Number(picked.has(key(row))), 0));
  const pick = (row: T, on: boolean) => (chosen = on ? [...chosen!, key(row)] : chosen!.filter((one) => one !== key(row)));
  function pickAll(on: boolean) {
    const here = new Set(shown.map(key));
    chosen = [...chosen!.filter((one) => !here.has(one)), ...(on ? here : [])];
  }

  let card: HTMLElement;
  // A row that goes away takes the focus with it: the one in its place gets it, or the table's main button.
  $effect.pre(() => {
    void rows;
    const row = document.activeElement?.closest('tr');
    if (!row || !card?.contains(row)) return;
    const at = [...row.parentElement!.children].indexOf(row);
    void tick().then(() => {
      if (row.isConnected || (document.activeElement && document.activeElement !== document.body)) return;
      const left = card.querySelectorAll('tbody tr:not(.spacer)');
      const next = left[Math.min(at, left.length - 1)]?.querySelectorAll<HTMLElement>('td a, td button');
      (next?.length ? next[next.length - 1] : (card.querySelector<HTMLElement>('.btn-primary') ?? card.querySelector<HTMLElement>('button')))?.focus();
    });
  });

  function toggle(column: Column<T>) {
    sort = { key: column.key, down: sort?.key === column.key ? !sort.down : false };
  }
  const direction = (column: Column<T>) => (sort?.key !== column.key ? undefined : sort.down ? 'descending' : 'ascending');
  const classOf = (column: Column<T>) => `${column.num ? 'num' : ''} ${column.from ? HIDE[column.from] : ''}`;
  const measure = (table: HTMLElement) => {
    rowHeight = parseFloat(getComputedStyle(table).getPropertyValue('--o-row-h')) || 36;
  };
</script>

<div class="card" bind:this={card}>
  {#if filter || toolbar}
    <div class="flex flex-wrap items-center gap-2 border-b border-border p-2">
      {#if filter}
        <div class="relative w-full max-w-64 min-w-0">
          <Icon name="search" class="pointer-events-none absolute start-2.5 top-1/2 size-3.5 -translate-y-1/2 text-subtle" />
          <input type="search" class="input input-sm ps-8" placeholder={filter} aria-label={filter} bind:value={query} />
        </div>
        <span class="text-xs text-subtle" role="status">{query ? t('shown', { shown: shown.length, total: rows.length }) : ''}</span>
      {/if}
      {#if toolbar}<div class="ms-auto flex flex-wrap items-center gap-2">{@render toolbar()}</div>{/if}
    </div>
  {/if}
  {#if rows.length === 0 && empty}
    {@render empty()}
  {:else if shown.length === 0}
    <EmptyState icon="search" title={t('noMatch')} />
  {:else}
    <!-- Focusable, so the keyboard can scroll it too. -->
    <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
    <div
      class="overflow-auto focus-visible:-outline-offset-2 {virtual ? 'max-h-[70dvh]' : ''}"
      role="region"
      aria-label={label}
      tabindex="0"
      bind:clientHeight={viewport}
      onscroll={(event) => (scrollTop = event.currentTarget.scrollTop)}
    >
      <table class="table-grid {virtual ? 'fixed-rows' : ''}" aria-label={label} aria-rowcount={virtual ? shown.length + 1 : undefined} {@attach measure}>
        <thead>
          <tr>
            {#if choosing}<th scope="col" class="w-8"><span class="sr-only">{t('choose')}</span><input type="checkbox" class="checkbox align-middle" aria-label={t('all')} checked={pickedHere === shown.length} indeterminate={pickedHere > 0 && pickedHere < shown.length} onchange={(event) => pickAll(event.currentTarget.checked)} /></th>{/if}
            {#each columns as column (column.key)}
              <th scope="col" class={classOf(column)} aria-sort={direction(column)}>
                {#if column.value && column.sortable !== false}
                  <button type="button" class="th-sort" onclick={() => toggle(column)}>
                    {column.label}<Icon name={direction(column) === 'descending' ? 'chevron-down' : 'chevron-up'} class={direction(column) ? '' : 'invisible'} />
                  </button>
                {:else}<span class={column.quiet ? 'sr-only' : ''}>{column.label}</span>{/if}
              </th>
            {/each}
          </tr>
        </thead>
        <tbody>
          {#if range.from > 0}<tr class="spacer plain" aria-hidden="true"><td colspan={width} style:height="{range.from * rowHeight}px"></td></tr>{/if}
          {#each shown.slice(range.from, range.to) as row, i (key(row))}
            <tr class={virtual ? ((range.from + i) % 2 ? 'band' : 'plain') : ''} aria-rowindex={virtual ? range.from + i + 2 : undefined}>
              {#if choosing}<td class="w-8"><input type="checkbox" class="checkbox align-middle" aria-label={t('one', { name: nameOf!(row) })} checked={picked.has(key(row))} onchange={(event) => pick(row, event.currentTarget.checked)} /></td>{/if}
              {#each columns as column (column.key)}
                <td class={classOf(column)}>{#if column.cell}{@render column.cell(row)}{:else}{column.value?.(row) ?? ''}{/if}</td>
              {/each}
            </tr>
          {/each}
          {#if range.to < shown.length}<tr class="spacer plain" aria-hidden="true"><td colspan={width} style:height="{(shown.length - range.to) * rowHeight}px"></td></tr>{/if}
        </tbody>
      </table>
    </div>
  {/if}
</div>
