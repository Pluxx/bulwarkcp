<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import type { Schemas } from '#lib/api/types.ts';
  import { date, serverMonth, traffic } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import UsageBar from '#lib/ui/UsageBar.svelte';
  import { trafficOptions } from './queries.ts';

  type Month = Schemas['ServerTraffic']['months'][number];
  const t = messages('monitoring.traffic', {
    title: 'Traffic by month', text: 'What the whole server sends and receives. Many hosters include a fixed amount.', off: 'Nobody counts it at the moment.', turnOn: 'Count traffic', settings: 'Settings', waiting: 'The first numbers come within a minute.',
    used: '{used} of {total} used', free: '{used} used, no limit set', month: 'Month', received: 'Received', sent: 'Sent', since: 'counted since {date}', from: 'from {date}',
  });
  const query = createQuery(trafficOptions);
  let editing = $state(false);
  const columns: Column<Month>[] = [
    { key: 'month', label: t('month'), value: (row) => row.start, cell: name },
    { key: 'received', label: t('received'), value: (row) => row.received, cell: received, num: true },
    { key: 'sent', label: t('sent'), value: (row) => row.sent, cell: sent, num: true },
  ];
</script>

{#snippet name(row: Month)}{const from = $derived(serverMonth(row.start))}{from.name}{#if row.since > row.start}<span class="block text-xs text-muted">{t('since', { date: date(row.since) })}</span>{:else if from.day > 1}<span class="block text-xs text-muted">{t('from', { date: from.date })}</span>{/if}{/snippet}
{#snippet received(row: Month)}{traffic(row.received)}{/snippet}
{#snippet sent(row: Month)}{traffic(row.sent)}{/snippet}

<div id="traffic" class="grid scroll-mt-4 gap-3">
  <Section title={t('title')} text={t('text')}>
    {#snippet actions()}{#if query.data && allowed('setServerTraffic')}<button type="button" class="btn btn-sm" onclick={() => (editing = true)}><Icon name={query.data.plan.enabled ? 'sliders' : 'activity'} />{query.data.plan.enabled ? t('settings') : t('turnOn')}</button>{/if}{/snippet}
    <Load {query} rows={2}>
      {#snippet children({ plan, used, months })}
        <div class="border-t border-border px-4 py-3 text-[13px]">
          {#if !plan.enabled}<p class="text-muted">{t('off')}</p>
          {:else if !months.length}<p class="text-muted">{t('waiting')}</p>
          {:else if plan.limit_gb}<p>{t('used', { used: traffic(used), total: traffic(plan.limit_gb * 1e9) })}</p><UsageBar label={t('title')} {used} total={plan.limit_gb * 1e9} class="max-w-xl" />
          {:else}<p>{t('free', { used: traffic(used) })}</p>{/if}
        </div>
      {/snippet}
    </Load>
  </Section>
  {#if query.data?.months.length}<Table label={t('month')} rows={query.data.months} {columns} key={(row) => row.start} />{/if}
</div>
{#if editing && query.data}{#await import('./TrafficPlan.svelte') then { default: TrafficPlan }}<TrafficPlan plan={query.data.plan} onclose={() => (editing = false)} />{/await}{/if}
