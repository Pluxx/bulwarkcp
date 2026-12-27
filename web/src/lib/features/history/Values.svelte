<script lang="ts">
  import { maskEmails } from '#lib/mask.ts';
  import DiffView from '#lib/features/sites/DiffView.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import { fieldName } from './fields.ts';
  import * as history from './history.ts';

  const t = messages('history.values', { before: 'Before', after: 'After', later: 'Changed again since. Now: {value}', laterLong: 'Changed again since.', compare: 'Changes: {name}' });
  const { isLong } = history;
  const plainText = (field: string, value: string) => maskEmails(history.plainText(field, value));
  const valueText = (field: string, value: string) => maskEmails(history.valueText(field, value));
  type Row = { field: string; from: string; to: string; later?: string };
  /** Settings with two values each; long ones as the lines that differ. */
  let { rows }: { rows: Row[] } = $props();
</script>

<dl class="divide-y divide-border border-y border-border text-[13px]">
  {#each rows as { field, from, to, later } (field)}
    {const name = $derived(fieldName(field))}
    <div class="grid gap-1 py-2.5">
      <dt class="[overflow-wrap:anywhere] {name ? 'font-medium' : 'font-mono text-xs'}">{name ?? field}</dt>
      {#if isLong(field, from, to)}<dd><DiffView label={t('compare', { name: name ?? field })} before={plainText(field, from)} after={plainText(field, to)} class="max-h-72" /></dd>
      {:else}<dd class="flex flex-wrap items-center gap-x-2 [overflow-wrap:anywhere]"><span class="min-w-0 text-muted"><span class="sr-only">{t('before')}:{' '}</span>{valueText(field, from)}</span><Icon name="arrow-right" class="size-3.5 text-subtle" /><span class="min-w-0 font-medium"><span class="sr-only">{t('after')}:{' '}</span>{valueText(field, to)}</span></dd>{/if}
      {#if later !== undefined}<dd class="flex items-start gap-1 text-xs"><Icon name="triangle-alert" class="mt-px size-3.5 text-warning" /><span class="min-w-0 [overflow-wrap:anywhere]">{isLong(field, later) ? t('laterLong') : t('later', { value: valueText(field, later) })}</span></dd>{/if}
    </div>
  {/each}
</dl>
