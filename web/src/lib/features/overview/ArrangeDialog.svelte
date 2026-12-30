<script lang="ts">
  import { tick } from 'svelte';
  import { messages } from '#lib/i18n/index.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import { arrangement, complete, move, type Block } from './arrangement.svelte.ts';

  const t = messages('overview.arrange', {
    title: 'Arrange the overview', text: 'For this browser only. Open alerts always stay at the top.', numbers: 'Numbers', hardware: 'Hardware', server: 'Load of the server', jobs: 'Recent jobs', software: 'Software',
    up: 'Move {name} up', down: 'Move {name} down', moved: '{name}: place {place} of {count}', usual: 'Usual order', done: 'Done',
  });
  /** `among` are the blocks that this person gets at all. */
  let { among, onclose }: { among: readonly Block[]; onclose: () => void } = $props();
  const rows = $derived(arrangement.blocks.filter(({ block }) => among.includes(block)));
  let said = $state('');
  let list = $state<HTMLElement>();

  async function shift(block: Block, by: 1 | -1) {
    arrangement.set(move(arrangement.blocks, block, by, among));
    const place = rows.findIndex((one) => one.block === block);
    said = t('moved', { name: t(block), place: place + 1, count: rows.length });
    await tick();
    // The button may be switched off now, at the end of the list.
    const buttons = list?.querySelectorAll<HTMLButtonElement>(`[data-block="${block}"] button`);
    (by < 0 ? [buttons?.[0], buttons?.[1]] : [buttons?.[1], buttons?.[0]]).find((button) => button && !button.disabled)?.focus();
  }
  const show = (block: Block, shown: boolean) => arrangement.set(arrangement.blocks.map((one) => (one.block === block ? { block, shown } : one)));
</script>

<Dialog title={t('title')} {onclose}>
  <div class="grid gap-3">
    <p class="text-[13px] text-muted">{t('text')}</p>
    <ol class="divide-y divide-border rounded-md border border-border px-3" bind:this={list}>
      {#each rows as { block, shown }, at (block)}
        <li class="flex items-center gap-1 py-1.5" data-block={block}>
          <div class="min-w-0 flex-1"><Checkbox label={t(block)} bind:checked={() => shown, (value) => show(block, value)} /></div>
          <button type="button" class="btn btn-ghost btn-sm btn-icon" disabled={at === 0} aria-label={t('up', { name: t(block) })} onclick={() => shift(block, -1)}><Icon name="arrow-up" /></button>
          <button type="button" class="btn btn-ghost btn-sm btn-icon" disabled={at === rows.length - 1} aria-label={t('down', { name: t(block) })} onclick={() => shift(block, 1)}><Icon name="arrow-down" /></button>
        </li>
      {/each}
    </ol>
    <p class="sr-only" role="status">{said}</p>
  </div>
  {#snippet footer()}
    <button type="button" class="btn btn-ghost" onclick={() => arrangement.set(complete([]))}>{t('usual')}</button>
    <button type="button" class="btn btn-primary" onclick={onclose}>{t('done')}</button>
  {/snippet}
</Dialog>
