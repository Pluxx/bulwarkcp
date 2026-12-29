<script lang="ts">
  import { createQuery, keepPreviousData } from '@tanstack/svelte-query';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import ChartGrid from '#lib/features/monitoring/ChartGrid.svelte';
  import MetricChart from '#lib/features/monitoring/MetricChart.svelte';
  import type { ChartSpec, Metric } from '#lib/features/monitoring/series.ts';
  import { bytes, metric, number, period } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Select from '#lib/ui/Select.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import { openSite } from '../site.ts';
  import { fillSteps, isRecent, RANGES, requestsOptions, trafficOptions, type SiteRequests } from './requests.ts';
  import { tip } from '#lib/ui/tip.ts';

  const t = messages('sites.requests', {
    range: 'Time range', domain: 'Domain', all: 'All domains', other: 'Other names', step: 'Per point: {time}',
    requests: 'Requests by status', ms: 'Average answer time', bytes: 'Data sent',
    s2xx: 'Answered normally.', s3xx: 'Sent on to another address, or not changed since the last visit.', s4xx: 'Refused or not found, for example a wrong address.', s5xx: 'The site or the server failed.', msHelp: 'From the arrival of a request to the end of the answer.', bytesHelp: 'The content that visitors received, without headers.',
    domains: 'By domain', total: 'one request, {bytes} sent|{count} requests, {bytes} sent', count: 'Requests', time: 'Answer time', sent: 'Data sent', failed: 'Errors', otherHelp: 'Names that lead to this site but are not in its list of domains',
    none: 'No requests in this period', noneText: 'New requests show up here within a few minutes.',
    paths: 'Most requested', pathsText: 'All domains, counted by whole days', path: 'Address', noPaths: 'Nothing was requested on these days',
  });
  type DomainRow = SiteRequests['domains'][number];
  const NAMES: Record<(typeof RANGES)[number], string> = { 1: '1 h', 24: '24 h', 168: '7 d', 720: '30 d', 2160: '90 d' };
  /** No domain can have this name. */
  const ALL = '*';

  const open = openSite();
  const site = $derived(open());
  const hours = $derived(RANGES.find((range) => String(range) === page.url.searchParams.get('range')) ?? 24);
  const domain = $derived(page.url.searchParams.get('domain') ?? undefined);
  // Hidden tabs don't ask, and coming back doesn't either: that would be more than once a minute.
  const query = createQuery(() => ({ ...requestsOptions(site.id, hours, domain), placeholderData: keepPreviousData, refetchInterval: isRecent(hours) && 60_000 }));
  const paths = createQuery(() => ({ ...trafficOptions(site.id, hours, true), placeholderData: keepPreviousData }));
  const columns = $derived(query.data && fillSteps(query.data));

  const nameOf = (name: string) => name || t('other');
  const choices = $derived([...new Set([...site.config.domains, ...(query.data?.domains.map((row) => row.domain) ?? []), ...(domain === undefined ? [] : [domain])])]);
  const urlOf = (range: number, name: string | undefined) => `?${new URLSearchParams({ range: String(range), ...(name !== undefined && { domain: name }) })}`;
  const show = (range: number, name: string | undefined) => void goto(urlOf(range, name), { replace: true, reset: false });

  const line = (id: string, title: string, unit: Metric['unit'], help: string): Metric => ({ id, title, unit, help, group: 'sites', kind: 'gauge', enabled: true, default: true });
  const chart = (title: string, metrics: Metric[]): ChartSpec => ({ key: metrics[0]!.id, group: 'sites', title, unit: metrics[0]!.unit, max: undefined, warn: undefined, metrics, labels: metrics.length > 1 ? metrics.map((one) => one.title) : [''] });
  const charts = [
    chart(t('requests'), [line('s2xx', '2xx', 'count', t('s2xx')), line('s3xx', '3xx', 'count', t('s3xx')), line('s4xx', '4xx', 'count', t('s4xx')), line('s5xx', '5xx', 'count', t('s5xx'))]),
    chart(t('ms'), [line('avg_ms', t('ms'), 'milliseconds', t('msHelp'))]),
    chart(t('bytes'), [line('bytes', t('bytes'), 'bytes', t('bytesHelp'))]),
  ];
  const total = (rows: DomainRow[], value: 'requests' | 'bytes') => rows.reduce((sum, row) => sum + row[value], 0);

  const domainColumns: Column<DomainRow>[] = [
    { key: 'domain', label: t('domain'), value: (row) => nameOf(row.domain), cell: domainCell },
    { key: 'requests', label: t('count'), value: (row) => row.requests, cell: requestsCell, num: true },
    { key: 's4xx', label: '4xx', value: (row) => row.s4xx, cell: clientErrors, num: true },
    { key: 's5xx', label: '5xx', value: (row) => row.s5xx, cell: serverErrors, num: true },
    { key: 'ms', label: t('time'), value: (row) => row.avg_ms, cell: timeCell, num: true, from: 'md' },
    { key: 'bytes', label: t('sent'), value: (row) => row.bytes, cell: bytesCell, num: true, from: 'sm' },
  ];
  type PathRow = { path: string; requests: number; errors: number };
  const pathColumns: Column<PathRow>[] = [
    { key: 'path', label: t('path'), value: (row) => row.path, cell: pathCell },
    { key: 'requests', label: t('count'), value: (row) => row.requests, cell: pathRequests, num: true },
    { key: 'errors', label: t('failed'), value: (row) => row.errors, cell: pathErrors, num: true },
  ];
</script>

{#snippet domainCell(row: DomainRow)}<a class="link break-all" href={urlOf(hours, row.domain)} aria-current={row.domain === domain ? 'true' : undefined} {...tip(row.domain ? undefined : t('otherHelp'))}>{nameOf(row.domain)}</a>{/snippet}
{#snippet requestsCell(row: DomainRow)}{number(row.requests)}{/snippet}
{#snippet clientErrors(row: DomainRow)}{number(row.s4xx)}{/snippet}
{#snippet serverErrors(row: DomainRow)}{number(row.s5xx)}{/snippet}
{#snippet timeCell(row: DomainRow)}{metric(row.avg_ms, 'milliseconds')}{/snippet}
{#snippet bytesCell(row: DomainRow)}{bytes(row.bytes)}{/snippet}
{#snippet pathCell(row: PathRow)}<span class="font-mono text-xs break-all whitespace-normal">{row.path}</span>{/snippet}
{#snippet pathRequests(row: PathRow)}{number(row.requests)}{/snippet}
{#snippet pathErrors(row: PathRow)}{number(row.errors)}{/snippet}

<div class="flex flex-wrap items-end gap-x-4 gap-y-3">
  <Select class="w-full max-w-64" label={t('domain')} value={domain ?? ALL} options={[{ value: ALL, label: t('all') }, ...choices.map((name) => ({ value: name, label: nameOf(name) }))]} onchange={({ currentTarget: { value } }) => show(hours, value === ALL ? undefined : value)} />
  <div class="segmented" role="group" aria-label={t('range')}>
    {#each RANGES as range (range)}<button type="button" aria-pressed={range === hours} onclick={() => show(range, domain)}>{NAMES[range]}</button>{/each}
  </div>
  {#if query.data}<p class="ms-auto text-xs text-subtle">{t('step', { time: period(query.data.step) })}</p>{/if}
</div>

{#if query.data && columns}
  <div class="relative grid gap-6" aria-busy={query.isPlaceholderData}>
    {#if query.data.domains.length === 0}
      <div class="card"><EmptyState icon="chart" title={t('none')} text={t('noneText')} /></div>
    {:else}
      <h2 class="sr-only">{t('count')}</h2>
      <ChartGrid {charts} columns={3}>{#snippet chart(spec)}<MetricChart {spec} data={columns} sync="requests" />{/snippet}</ChartGrid>
      <div>
        <div class="mb-2 flex flex-wrap items-baseline justify-between gap-x-3">
          <h2 class="text-[15px] font-semibold">{t('domains')}</h2>
          <p class="text-xs text-muted">{t('total', { count: total(query.data.domains, 'requests'), bytes: bytes(total(query.data.domains, 'bytes')) })}</p>
        </div>
        <Table label={t('domains')} rows={query.data.domains} columns={domainColumns} key={(row) => row.domain} />
      </div>
    {/if}
  </div>
{:else if query.isError}
  <div class="card"><ErrorState error={query.error} retry={() => query.refetch()} /></div>
{:else}
  <div class="grid gap-3 md:grid-cols-2 xl:grid-cols-3">{#each charts as spec (spec.key)}<Skeleton class="h-56" />{/each}</div>
{/if}

<div>
  <div class="mb-2 flex flex-wrap items-baseline justify-between gap-x-3">
    <h2 class="text-[15px] font-semibold">{t('paths')}</h2>
    <p class="text-xs text-muted">{t('pathsText')}</p>
  </div>
  {#if paths.data}
    <Table label={t('paths')} rows={paths.data.top_paths} columns={pathColumns} key={(row) => row.path}>
      {#snippet empty()}<EmptyState icon="chart" title={t('noPaths')} heading="h3" />{/snippet}
    </Table>
  {:else if paths.isError}<div class="card"><ErrorState error={paths.error} retry={() => paths.refetch()} /></div>
  {:else}<div class="card"><Skeleton rows={4} /></div>{/if}
</div>

