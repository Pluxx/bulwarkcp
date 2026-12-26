<script lang="ts">
  import { MediaQuery } from 'svelte/reactivity';
  import { messages } from '#lib/i18n/index.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import ModuleButton from './ModuleButton.svelte';
  import { safeUrl, type Block, type Button, type Row } from './module.ts';

  const t = messages('modules.table', { label: 'Table', none: 'Nothing here yet', search: 'Search this list', actions: 'Actions', leaves: '(opens {host} in a new tab, outside of the panel)' });
  const LOOK = { info: 'info', warning: 'warning', danger: 'failed', success: 'ok' } as const;
  /** From here on a list can be searched. */
  const LONG = 10;
  const STEP = 50;
  type Line = Row & { at: number };
  let { block, pressed, onpress }: { block: Block; pressed?: Button; onpress: (button: Button) => void } = $props();
  const rows = $derived((block.rows ?? []).map((row, at): Line => ({ ...row, at })));
  const names = $derived(block.columns ?? []);
  const nameOf = ({ cells }: Line) => cells?.[0]?.text ?? '';
  const textOf = ({ cells }: Line) => (cells ?? []).map(({ text, note = '' }) => `${text} ${note}`).join(' ');
  const narrow = new MediaQuery('width < 48rem');
  /** On a phone the other columns stand below the name: next to it there is no room for them and the buttons. */
  const below = $derived(narrow.current ? names.slice(1) : []);
  const columns = $derived<Column<Line>[]>([
    ...(narrow.current ? names.slice(0, 1) : names).map((label, i) => ({ key: String(i), label, cell, sortable: false, ...(i === 0 && { value: textOf }) })),
    ...(rows.some(({ buttons }) => buttons?.length) ? [{ key: 'actions', label: t('actions'), quiet: true, num: true, cell: actions }] : []),
  ]);
</script>

{#snippet cell(line: Line, column: string)}
  {@render content(line, column)}
  {#if column === '0'}
    {#each below as label, i (i)}
      {const { text, tone } = $derived(line.cells?.[i + 1] ?? { text: '' })}
      {#if text}<div class="mt-1 flex items-baseline gap-2"><span class={tone || below.length < 2 ? 'sr-only' : 'shrink-0 text-xs text-muted'}>{label}</span><div class="min-w-0">{@render content(line, String(i + 1))}</div></div>{/if}
    {/each}
  {/if}
{/snippet}
{#snippet content({ cells }: Line, column: string)}
  {const { text = '', note, url, tone } = $derived(cells?.[Number(column)] ?? { text: '' })}
  {const href = $derived(safeUrl(url))}
  <span class="block min-w-20 [overflow-wrap:anywhere]">
    {#if href}<a class="link" {href} target="_blank" rel="noopener noreferrer">{@render word(text, tone)}<Icon name="external-link" class="ms-1 inline size-3.5 align-[-2px] text-muted" /><span class="sr-only">{t('leaves', { host: new URL(href).host })}</span></a>
    {:else}{@render word(text, tone)}{/if}
  </span>
  {#if note}<span class="block text-xs [overflow-wrap:anywhere] text-muted">{note}</span>{/if}
{/snippet}
{#snippet word(text: string, tone: keyof typeof LOOK | undefined)}{#if tone}<State state={LOOK[tone]} label={text} />{:else}{text}{/if}{/snippet}
{#snippet actions(line: Line)}
  <span class="inline-flex flex-wrap justify-end gap-2 max-sm:pe-2.5">{#each line.buttons ?? [] as button, i (i)}<ModuleButton {button} busy={pressed === button} of={nameOf(line)} onclick={() => onpress(button)} />{/each}</span>
{/snippet}

<Table label={block.caption || t('label')} {rows} {columns} key={({ at }) => at} {nameOf} step={STEP} filter={rows.length > LONG ? t('search') : undefined}>
  {#snippet empty()}<EmptyState icon="list-checks" title={block.empty || t('none')} />{/snippet}
</Table>
