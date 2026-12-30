<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { metric, number } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';

  const t = messages('sites.slowPages', {
    title: 'Slowest pages', range: 'Time range of the slowest pages', day: '24 h', week: '7 d', path: 'Address', count: 'Requests', average: 'On average', longest: 'Longest', none: 'No requests in this period',
    order: 'The paths that took the most time in total come first.', cut: 'The log is longer than what was read, so older requests are missing.',
  });
  type Page = Schemas['SlowPage'];
  let { id }: { id: number } = $props();
  let hours = $state<24 | 168>(24);
  const query = createQuery(() => ({ queryKey: keys.siteLooks(id, 'slow-pages', hours), queryFn: ({ signal }) => ok(api.GET('/sites/{site_id}/slow-pages', { params: { path: { site_id: id }, query: { hours } }, signal })), staleTime: 60_000, refetchOnWindowFocus: false }));
  const columns: Column<Page>[] = [
    { key: 'path', label: t('path'), value: ({ path }) => path, cell: path },
    { key: 'average', label: t('average'), value: ({ avg_ms }) => avg_ms, cell: average, num: true },
    { key: 'longest', label: t('longest'), value: ({ max_ms }) => max_ms, cell: longest, num: true, from: 'sm' },
    { key: 'count', label: t('count'), value: ({ count }) => count, cell: count, num: true, from: 'sm' },
  ];
</script>

{#snippet path(page: Page)}<span class="font-mono text-xs break-all whitespace-normal">{page.path}</span>{/snippet}
{#snippet average(page: Page)}{metric(page.avg_ms, 'milliseconds')}{/snippet}
{#snippet longest(page: Page)}{metric(page.max_ms, 'milliseconds')}{/snippet}
{#snippet count(page: Page)}{number(page.count)}{/snippet}

<div class="grid gap-3 p-4">
  <div class="flex flex-wrap items-center gap-3">
    <div class="segmented" role="group" aria-label={t('range')}>
      <button type="button" aria-pressed={hours === 24} onclick={() => (hours = 24)}>{t('day')}</button>
      <button type="button" aria-pressed={hours === 168} onclick={() => (hours = 168)}>{t('week')}</button>
    </div>
    <p class="text-xs text-muted">{t('order')} {#if query.data?.cut}{t('cut')}{/if}</p>
  </div>
  <Load {query} rows={4}>
    {#snippet children({ pages })}
      <Table label={t('title')} rows={pages} {columns} key={(page) => page.path}>{#snippet empty()}<EmptyState icon="stopwatch" title={t('none')} heading="h3" />{/snippet}</Table>
    {/snippet}
  </Load>
</div>
