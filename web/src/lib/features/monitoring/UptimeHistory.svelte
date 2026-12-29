<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { duration } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { percent, shortHistory } from './availability.ts';

  const t = messages('uptime.history', {
    title: 'History of {url}', close: 'Close', availability: 'Available: {percent} % of the watched time in the last 30 days.', none: 'This check was not watched long enough yet.',
    short: 'The history is shorter than 30 days. It starts here:', gaps: 'Paused time and time without the panel do not count.', outages: 'Outages of the last 90 days', calm: 'No outages were recorded.', ongoing: 'Still down', lasted: 'Lasted {time}',
  });
  let { check, onclose }: { check: Schemas['UptimeCheck']; onclose: () => void } = $props();
  const query = createQuery(() => ({ queryKey: keys.uptimeHistory(check.id), queryFn: () => ok(api.GET('/uptime/{id}/history', { params: { path: { id: check.id } } })) }));
</script>

<Dialog title={t('title', { url: check.url })} {onclose}>
  <Load {query}>
    {#snippet children(history)}
      <div class="grid gap-3 text-[13px]">
        {#if history.availability === undefined}<p>{t('none')}</p>
        {:else}<p class="font-medium">{t('availability', { percent: percent(history.availability) })}</p>{/if}
        {#if history.since && shortHistory(history.since)}<Notice>{t('short')} <Time at={history.since} /></Notice>{/if}
        <p class="text-muted">{t('gaps')}</p>
        <h3 class="text-[13px] font-semibold">{t('outages')}</h3>
        {#if history.outages.length === 0}<p class="text-muted">{t('calm')}</p>{/if}
        <ul class="divide-y divide-border">
          {#each history.outages as outage (outage.started_at)}
            <li class="py-2">
              <p><Time at={outage.started_at} /> · {outage.ended_at ? t('lasted', { time: duration(outage.ended_at - outage.started_at) }) : t('ongoing')}</p>
              <p class="text-xs break-words text-muted">{outage.reason}</p>
            </li>
          {/each}
        </ul>
      </div>
    {/snippet}
  </Load>
  {#snippet footer()}<button type="button" class="btn" onclick={onclose}>{t('close')}</button>{/snippet}
</Dialog>
