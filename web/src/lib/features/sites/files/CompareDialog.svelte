<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import DiffView from '../DiffView.svelte';
  import { join } from './paths.ts';
  import { fileSource } from './source.ts';

  const t = messages('sites.compare', {
    title: 'Compare two files', text: 'From {before} to {after}. Lines that only the first file has are marked with -, those that only the second one has with +.', swap: 'Swap', close: 'Close', binary: 'At least one of them is no text file.', diff: 'Differences', ends: 'They differ only in their line ends (Windows and Unix).',
  });
  /** The older file comes first. */
  let { folder, names, onclose }: { folder: string; names: readonly [string, string]; onclose: () => void } = $props();
  const source = fileSource();
  let swapped = $state(false);
  const order = $derived(swapped ? ([names[1], names[0]] as const) : names);
  // Read anew each time: a file may have changed since.
  const query = createQuery(() => ({
    queryKey: source.key('files', 'compare', folder, ...names), gcTime: 0, staleTime: 0,
    queryFn: async () => new Map(await Promise.all(names.map(async (name) => [name, await source.read(join(folder, name))] as const))),
  }));
  const plain = (text: string) => text.replace(/\r\n?/g, '\n');
</script>

<Dialog title={t('title')} size="log" {onclose}>
  <Load {query} rows={6}>
    {#snippet children(files)}
      {const [before, after] = $derived([files.get(order[0])!, files.get(order[1])!])}
      <div class="grid gap-3 text-[13px]">
        {#if before.binary || after.binary}<Notice type="warning">{t('binary')}</Notice>
        {:else if before.text !== after.text && plain(before.text) === plain(after.text)}<Notice type="info">{t('ends')}</Notice>
        {:else}
          <p class="break-words">{t('text', { before: order[0], after: order[1] })}</p>
          <DiffView label={t('diff')} before={plain(before.text)} after={plain(after.text)} class="max-h-[60dvh]" />
        {/if}
      </div>
    {/snippet}
  </Load>
  {#snippet footer()}
    <button type="button" class="btn btn-ghost" onclick={() => (swapped = !swapped)}>{t('swap')}</button>
    <button type="button" class="btn" onclick={onclose}>{t('close')}</button>
  {/snippet}
</Dialog>
