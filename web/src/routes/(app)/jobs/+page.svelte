<script lang="ts">
  import { onMount } from 'svelte';
  import { createInfiniteQuery } from '@tanstack/svelte-query';
  import { page } from '$app/state';
  import { api, ok } from '#lib/api/client.ts';
  import type { Job } from '#lib/api/types.ts';
  import { duration } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { jobsPanel } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import JobState from '#lib/features/jobs/JobState.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';

  const t = messages('jobs', { title: 'Jobs', job: 'Job', state: 'State', by: 'Started by', started: 'Started', took: 'Duration', filter: 'Filter jobs', none: 'No jobs yet', noneText: 'Slow work such as creating a site or a backup runs as a job.', all: 'All states', failed: 'Failed', running: 'Running', done: 'Done', stateLabel: 'State', more: 'Load older jobs' });
  let state = $state<'' | 'failed' | 'running' | 'done'>('');
  const query = createInfiniteQuery(() => ({
    queryKey: keys.jobs.list({ state, paged: true }),
    queryFn: ({ pageParam }) => ok(api.GET('/jobs', { params: { query: { ...(state && { state }), ...(pageParam && { before: pageParam }) } } })),
    initialPageParam: 0,
    // The API does not say whether more follow; an empty page ends the list.
    getNextPageParam: (last: Job[]) => last.at(-1)?.id,
  }));
  const jobs = $derived(query.data?.pages.flat());
  const took = (job: Job) => (job.started_at && job.finished_at ? job.finished_at - job.started_at : undefined);
  // Where a notification leads.
  onMount(() => {
    const id = Number(page.url.searchParams.get('job'));
    if (Number.isInteger(id) && id > 0) jobsPanel.show(id);
  });
  const columns: Column<Job>[] = [
    { key: 'title', label: t('job'), value: (j) => j.title, cell: title },
    { key: 'state', label: t('state'), value: (j) => j.state, cell: status },
    { key: 'actor', label: t('by'), value: (j) => j.actor, from: 'md' },
    { key: 'created', label: t('started'), value: (j) => j.created_at, cell: created, from: 'sm' },
    { key: 'took', label: t('took'), value: took, cell: length, num: true, from: 'lg' },
  ];
</script>

{#snippet title(job: Job)}<button type="button" class="link min-h-6 text-start font-medium" onclick={() => jobsPanel.show(job.id)}>{job.title}</button>{/snippet}
{#snippet status(job: Job)}<JobState {job} />{/snippet}
{#snippet created(job: Job)}<Time at={job.created_at} />{/snippet}
{#snippet length(job: Job)}{took(job) === undefined ? '' : duration(took(job)!)}{/snippet}

<PageHeader title={t('title')} />
<Page>
  {#if jobs}
    <Table folds={false} label={t('title')} rows={jobs} {columns} key={(j) => j.id} filter={t('filter')}>
      {#snippet toolbar()}
        <select class="select input-sm w-36" aria-label={t('stateLabel')} bind:value={state}>
          <option value="">{t('all')}</option><option value="running">{t('running')}</option><option value="failed">{t('failed')}</option><option value="done">{t('done')}</option>
        </select>
      {/snippet}
      {#snippet empty()}<EmptyState icon="layers" title={t('none')} text={t('noneText')} />{/snippet}
    </Table>
    {#if query.hasNextPage}<div><button type="button" class="btn" disabled={query.isFetchingNextPage} onclick={() => query.fetchNextPage()}>{t('more')}</button></div>{/if}
  {:else if query.isError}
    <ErrorState error={query.error} retry={() => query.refetch()} />
  {:else}
    <Skeleton rows={8} />
  {/if}
</Page>
