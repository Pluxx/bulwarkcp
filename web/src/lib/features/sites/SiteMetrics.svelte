<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { metricHistory } from '#lib/features/monitoring/history.svelte.ts';
  import ChartGrid from '#lib/features/monitoring/ChartGrid.svelte';
  import MetricChart from '#lib/features/monitoring/MetricChart.svelte';
  import { catalogOptions } from '#lib/features/monitoring/queries.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toastError } from '#lib/toast.svelte.ts';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import { basicMetrics, chartsOf } from './metrics.ts';

  const t = messages('sites.metrics', {
    title: 'Usage', range: 'Time range', live: 'Live', hour: '1 h', day: '24 h', week: '7 d',
    off: 'The memory and processor use of this site is not recorded.', record: 'Record it', more: 'More metrics',
  });
  let { name }: { name: string } = $props();
  const RANGES = [['live', 1], ['hour', 1], ['day', 24], ['week', 168]] as const;
  let range = $state<(typeof RANGES)[number][0]>('live');
  let saving = $state(false);

  const catalog = createQuery(catalogOptions);
  const charts = $derived(chartsOf(name, catalog.data ?? []));
  const ids = $derived(charts.flatMap(({ metrics }) => metrics.map(({ id }) => id)));
  const offered = $derived(allowed('selectMetrics') ? basicMetrics(name, catalog.data ?? []) : []);
  const history = metricHistory(() => ({ hours: RANGES.find(([id]) => id === range)![1], live: range === 'live' && ids.length > 0, ids, enabled: ids.length > 0 }));

  async function record() {
    saving = true;
    try {
      const enabled = catalog.data!.filter((metric) => metric.enabled).map(({ id }) => id);
      await ok(api.PUT('/metrics/catalog', { body: { enabled: [...enabled, ...offered] } }));
      await queryClient.invalidateQueries({ queryKey: keys.metrics.all });
    } catch (error) {
      toastError(error);
    } finally {
      saving = false;
    }
  }
</script>

{#if charts.length}
  <section aria-labelledby="site-usage">
    <div class="mb-2 flex flex-wrap items-center gap-2">
      <h2 id="site-usage" class="me-auto text-[15px] font-semibold">{t('title')}</h2>
      <div class="segmented" role="group" aria-label={t('range')}>
        {#each RANGES as [id] (id)}<button type="button" aria-pressed={range === id} onclick={() => (range = id)}>{t(id)}</button>{/each}
      </div>
      {#if allowed('selectMetrics')}<a class="btn btn-ghost btn-sm" href="/monitoring">{t('more')}</a>{/if}
    </div>
    {#if history.data}
      {const now = $derived(history.data)}
      <ChartGrid {charts} columns={3}>{#snippet chart(spec)}<MetricChart {spec} data={now} sync="site" />{/snippet}</ChartGrid>
    {:else if history.query.isError}
      <div class="card"><ErrorState error={history.query.error} retry={() => history.query.refetch()} /></div>
    {:else}
      <div class="grid gap-3 md:grid-cols-2 xl:grid-cols-3">{#each charts as spec (spec.key)}<Skeleton class="h-48" />{/each}</div>
    {/if}
  </section>
{:else if offered.length}
  <p class="flex flex-wrap items-center gap-x-3 gap-y-1 text-[13px] text-muted">{t('off')}<button type="button" class="btn btn-sm" disabled={saving} onclick={record}>{t('record')}</button></p>
{/if}
