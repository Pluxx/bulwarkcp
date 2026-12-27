<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { causeOf } from '#lib/features/monitoring/causes.ts';
  import { metricHistory } from '#lib/features/monitoring/history.svelte.ts';
  import ChartGrid from '#lib/features/monitoring/ChartGrid.svelte';
  import MetricChart from '#lib/features/monitoring/MetricChart.svelte';
  import { catalogOptions } from '#lib/features/monitoring/queries.ts';
  import { chartsByGroup } from '#lib/features/monitoring/series.ts';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import { refresh } from './refresh.svelte.ts';
  import VirtualServer from './VirtualServer.svelte';

  /** The first chart of the four groups everybody needs; the rest is under Monitoring. */
  const SHOWN = ['cpu', 'memory', 'disk', 'network'];
  const catalog = createQuery(catalogOptions);
  const charts = $derived(chartsByGroup(catalog.data ?? []).filter(({ group }) => SHOWN.includes(group)).map(({ charts }) => charts[0]!));
  const virtual = $derived((catalog.data ?? []).filter((metric) => metric.virtual && metric.enabled));
  const ids = $derived([...new Set([...charts.flatMap(({ metrics }) => metrics), ...virtual].map(({ id }) => id))]);
  const history = metricHistory(() => ({ hours: 1, live: refresh.every > 0 && ids.length > 0, every: refresh.every, ids, enabled: ids.length > 0 }));
</script>

{#if catalog.isError || history.query.isError}
  <div class="card"><ErrorState error={catalog.error ?? history.query.error} retry={() => { void catalog.refetch(); void history.query.refetch(); }} /></div>
{:else}
  {#if history.data}
    {const now = $derived(history.data)}
    <ChartGrid {charts} columns={4}>{#snippet chart(spec)}<MetricChart {spec} data={now} sync="overview" cause={causeOf(spec.group)} />{/snippet}</ChartGrid>
    {#if virtual.length}<VirtualServer metrics={virtual} data={now} />{/if}
  {:else if catalog.isPending || ids.length}
    <div class="grid gap-3 md:grid-cols-2 2xl:grid-cols-4">{#each SHOWN as group (group)}<Skeleton class="h-48" />{/each}</div>
  {/if}
{/if}
