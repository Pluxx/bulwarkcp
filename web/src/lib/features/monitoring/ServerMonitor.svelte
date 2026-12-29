<script lang="ts">
  import { widthOf } from '#lib/ui/width.ts';
  import { createQuery } from '@tanstack/svelte-query';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { stream } from '#lib/events/index.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import { causeOf } from './causes.ts';
  import DiskForecast from './DiskForecast.svelte';
  import { metricHistory } from './history.svelte.ts';
  import MetricChart from './MetricChart.svelte';
  import { catalogOptions, RANGES, type Range } from './queries.ts';
  import { chartsByGroup, spans } from './series.ts';
  import SummaryRow from './SummaryRow.svelte';
  import { groupName } from './texts.ts';

  const t = messages('monitoring.server', { range: 'Time range', live: 'Live', choose: 'Choose metrics', none: 'No metrics are recorded', noneText: 'Choose which values this server should keep.', offline: 'Reconnecting…' });
  const NAMES: Record<Range, string> = { 1: '1 h', 6: '6 h', 24: '24 h', 168: '7 d', 720: '30 d' };
  /** The least width of a chart in pixels. */
  const CHART = 300;
  let width = $state(0);
  const measure = widthOf((now) => (width = now));
  let choosing = $state(false);
  const wish = $derived(page.url.searchParams.get('range'));
  const live = $derived(wish === 'live');
  const hours = $derived<Range>(RANGES.find((range) => String(range) === wish) ?? 1);
  const catalog = createQuery(catalogOptions);
  const groups = $derived(chartsByGroup(catalog.data ?? []));
  const layout = $derived(spans(groups.map(({ charts }) => charts.length), Math.min(4, Math.max(1, Math.floor(width / CHART)))));
  const history = metricHistory(() => ({ hours, live }));
  const problem = $derived(catalog.error ?? history.query.error);

  const show = (range: string) => void goto(`?range=${range}`, { replace: true, reset: false });
</script>

<div class="flex flex-wrap items-center gap-2">
  <div class="segmented" role="group" aria-label={t('range')}>
    <button type="button" aria-pressed={live} onclick={() => show('live')}><span class="size-2 {live && stream.status === 'open' ? 'bg-success' : 'rounded-md border border-border-strong'}"></span>{t('live')}</button>
    {#each RANGES as range (range)}
      <button type="button" aria-pressed={!live && range === hours} onclick={() => show(String(range))}>{NAMES[range]}</button>
    {/each}
  </div>
  {#if live && stream.status !== 'open'}<span class="text-xs text-muted" role="status">{t('offline')}</span>{/if}
  {#if allowed('selectMetrics')}<button type="button" class="btn btn-sm ms-auto" disabled={!catalog.data} onclick={() => (choosing = true)}><Icon name="sliders" />{t('choose')}</button>{/if}
</div>

{#if catalog.data && history.data}
  {#if groups.length === 0}
    <div class="card"><EmptyState icon="activity" title={t('none')} text={t('noneText')} /></div>
  {:else}
    <DiskForecast />
    <SummaryRow catalog={catalog.data} data={history.data} />
    <div class="grid grid-cols-12 gap-x-3 gap-y-4" {@attach measure}>
      {#each groups as { group, charts }, i (group)}
        <section class="grid grid-cols-subgrid content-start gap-y-2" style:grid-column="span {Math.min(12, layout[i]!.reduce((sum, span) => sum + span, 0))}" aria-labelledby="group-{group}">
          {const cause = $derived(causeOf(group))}
          <div class="col-span-full flex items-baseline justify-between gap-3"><h2 id="group-{group}" class="text-[15px] font-semibold">{groupName(group)}</h2>{#if cause}<a class="link text-[13px]" href={cause.href}>{cause.label}</a>{/if}</div>
          {#each charts as spec, k (spec.key)}<div class="grid min-w-0" style:grid-column="span {layout[i]![k]}"><MetricChart {spec} data={history.data} /></div>{/each}
        </section>
      {/each}
    </div>
  {/if}
{:else if problem}
  <ErrorState error={problem} retry={() => { void catalog.refetch(); void history.query.refetch(); }} />
{:else}
  <Skeleton class="h-16" />
  <div class="grid gap-3 md:grid-cols-2 xl:grid-cols-3 2xl:grid-cols-4">{#each { length: 6 } as _, i (i)}<Skeleton class="h-48" />{/each}</div>
{/if}
{#if choosing && catalog.data}{#await import('./ChooseMetrics.svelte') then { default: ChooseMetrics }}<ChooseMetrics catalog={catalog.data} onclose={() => (choosing = false)} />{/await}{/if}
