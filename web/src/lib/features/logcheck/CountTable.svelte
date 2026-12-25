<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import State from '#lib/ui/State.svelte';
  import { amount, keyOf, SIGN, type Count } from './logcheck.ts';
  import SiteName from './SiteName.svelte';

  const t = messages('logcheck.counts', { what: 'Counted', now: 'Now', usual: 'Usual', state: 'Assessment', unknown: 'Not known yet', suspicious: 'Unusual', critical: 'Critical', ok: 'OK' });
  /** Numbers of a check beside what is usual. `verdicts` adds the word for each. */
  let { label, counts, verdicts = false }: { label: string; counts: readonly Count[]; verdicts?: boolean } = $props();
</script>

<table class="w-full text-[13px]" aria-label={label}>
  <thead>
    <tr class="border-y border-border bg-surface-2 text-xs text-subtle">
      <th scope="col" class="py-1.5 ps-4 pe-2 text-start font-medium">{t('what')}</th>
      <th scope="col" class="w-20 px-2 py-1.5 text-end font-medium">{t('now')}</th>
      <th scope="col" class="w-20 py-1.5 ps-2 pe-4 text-end font-medium">{t('usual')}</th>
    </tr>
  </thead>
  <tbody class="divide-y divide-border">
    {#each counts as count (keyOf(count))}
      <tr>
        <th scope="row" class="py-2 ps-4 pe-2 text-start font-normal">
          {#if verdicts}<span class="me-1.5 inline-block align-middle max-sm:mb-1 max-sm:block"><State state={SIGN[count.verdict]} label={t(count.verdict)} /></span>{/if}
          <span class={verdicts ? 'font-medium' : ''}>{count.title}</span>
          {#if count.site_id !== undefined}<span class="block text-xs text-muted"><SiteName {count} /></span>{/if}
        </th>
        <td class="px-2 py-2 text-end whitespace-nowrap tabular-nums {verdicts ? 'font-semibold' : ''}">{amount(count.now, count)}</td>
        <td class="py-2 ps-2 pe-4 text-end whitespace-nowrap text-muted tabular-nums">{#if count.usual === undefined}<span aria-hidden="true">–</span><span class="sr-only">{t('unknown')}</span>{:else}{amount(count.usual, count)}{/if}</td>
      </tr>
    {/each}
  </tbody>
</table>
