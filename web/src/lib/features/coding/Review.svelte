<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { onEvent } from '#lib/events/index.svelte.ts';
  import { duration } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import { reviewerOptions } from './queries.ts';
  import ReviewResult from './ReviewResult.svelte';

  const t = messages('coding.review', {
    label: 'Reviewer', idle: 'The reviewer checks everything that isn’t pushed yet.', check: 'Have it checked', running: 'The reviewer reads the project', stop: 'Stop', stopping: 'Stopping…',
    elsewhere: 'The reviewer is busy with another project. There is only one check at a time on this server.', setUp: 'Set up a reviewer',
  });
  type Props = { workspace: number; folder: string; /** Something isn't pushed yet. */ checkable: boolean; /** Nothing else around it is filled. */ primary: boolean };
  let { workspace, folder, checkable, primary }: Props = $props();
  const params = $derived({ path: { id: workspace } });
  const reviewer = createQuery(() => reviewerOptions(workspace));
  const review = createQuery(() => ({
    queryKey: keys.workspaceGit(workspace, 'review', folder), queryFn: () => ok(api.GET('/coding/workspaces/{id}/git/review', { params: { ...params, query: { folder } } })), enabled: reviewer.data?.enabled === true,
  }));
  const refresh = () => Promise.all([queryClient.invalidateQueries({ queryKey: keys.workspaceGit(workspace, 'review') }), queryClient.invalidateQueries({ queryKey: keys.workspaceReviewer(workspace) })]);
  $effect(() => onEvent('job', ({ data }) => {
    if (data.kind === 'coding.review') void refresh();
  }));

  const jobId = $derived(review.data?.job_id ?? 0);
  const job = createQuery(() => ({ queryKey: keys.jobs.one(jobId), queryFn: () => ok(api.GET('/jobs/{id}', { params: { path: { id: jobId } } })), enabled: jobId > 0 }));
  const startedAt = $derived(jobId ? (job.data?.job.started_at ?? 0) : 0);
  let now = $state(0);
  $effect(() => {
    if (!startedAt) return;
    const tick = () => (now = Date.now() / 1000);
    tick();
    const timer = setInterval(tick, 1000);
    return () => clearInterval(timer);
  });

  let starting = $state(false);
  let stopped = $state(0);
  const stopping = $derived(jobId > 0 && stopped === jobId);
  async function start() {
    if (starting) return;
    starting = true;
    await attempt(() => startJob(ok(api.POST('/coding/workspaces/{id}/git/review', { params, body: { folder } }))));
    await refresh();
    starting = false;
  }
  async function stop() {
    if (stopping) return;
    stopped = jobId;
    if (!(await attempt(() => ok(api.POST('/jobs/{id}/cancel', { params: { path: { id: stopped } } }))))) stopped = 0;
    await refresh();
  }
  const failed = $derived(reviewer.data === undefined && reviewer.isError ? reviewer : review.data === undefined && review.isError ? review : undefined);
</script>

{#if failed}<ErrorState error={failed.error!} retry={() => failed.refetch()} />
{:else if reviewer.data && !reviewer.data.enabled}
  {#if checkable}<p class="text-[13px]"><a class="link" href="/coding/{workspace}/settings">{t('setUp')}</a></p>{/if}
{:else if reviewer.data && review.data}
  {#if checkable || jobId}
    <section class="card flex flex-wrap items-center gap-x-3 gap-y-2 px-4 py-3 text-[13px]" aria-label={t('label')}>
      <p class="min-w-0 flex-1 basis-48"><span role="status">{jobId ? t('running') : reviewer.data.busy ? t('elsewhere') : t('idle')}</span>
        {#if startedAt}<span class="text-muted tabular-nums">{duration(now - startedAt)}</span>{/if}</p>
      <!-- One button for both, so that the focus stays on it. -->
      <button type="button" class="btn btn-sm {primary && !jobId && !review.data.at ? 'btn-primary' : ''}" aria-busy={starting || stopping} onclick={jobId ? stop : start}>
        {#if starting || stopping}<Icon name="loader" class="spin" />{:else}<Icon name={jobId ? 'square' : 'report-search'} />{/if}{jobId ? t(stopping ? 'stopping' : 'stop') : t('check')}
      </button>
    </section>
  {/if}
  {#if review.data.at}{#key review.data.at}<ReviewResult {workspace} {folder} review={review.data} />{/key}{/if}
{/if}
