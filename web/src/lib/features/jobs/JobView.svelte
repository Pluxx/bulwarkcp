<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Job } from '#lib/api/types.ts';
  import ExplainButton from '#lib/features/assistant/ExplainButton.svelte';
  import { duration } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { serverText } from '#lib/i18n/sentences.ts';
  import { jobsPanel } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toastError } from '#lib/toast.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import LogView from '#lib/ui/LogView.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import JobState from '#lib/features/jobs/JobState.svelte';
  import Time from '#lib/ui/Time.svelte';

  const t = messages('jobs.view', { log: 'Log of {title}', by: 'by {actor}', took: 'took {time}', cancel: 'Cancel job', result: 'Result', cancelling: 'Cancelling…', files: 'Open the restored copy in Files' });
  /** One job with its live log. Fills the height of its flex parent. */
  let { id }: { id: number } = $props();
  const query = createQuery(() => ({ queryKey: keys.jobs.one(id), queryFn: () => ok(api.GET('/jobs/{id}', { params: { path: { id } } })) }));
  let cancelling = $state(false);

  async function cancel() {
    cancelling = true;
    await ok(api.POST('/jobs/{id}/cancel', { params: { path: { id } } })).catch((error) => {
      cancelling = false;
      toastError(error);
    });
  }
  const took = (job: Job) => (job.started_at && job.finished_at ? duration(job.finished_at - job.started_at) : undefined);
</script>

<Load {query}>
  {#snippet children({ job, log })}
    <div class="flex items-start gap-2">
      <h3 class="min-w-0 flex-1 text-[15px] font-semibold break-words">{job.title}</h3>
      <span role="status"><JobState {job} /></span>
    </div>
    <p class="mb-3 text-xs text-muted"><Time at={job.created_at} /> {t('by', { actor: job.actor })}{#if took(job)}, {t('took', { time: took(job)! })}{/if}</p>
    {#if job.error}<div class="mb-3 grid gap-2"><Notice type="error">{job.error}</Notice><div><ExplainButton kind="job" siteId={job.site_id} subject={job.title} text={`${job.title}\n${job.error}\n\n${log.join('\n')}`} /></div></div>{/if}
    <!-- Its words may be those of an app, and as long as it likes. -->
    <div role="status" class="text-[13px] [overflow-wrap:anywhere] not-empty:mb-3">{#if job.result}{#if job.kind === 'stack.module'}<h4 class="text-xs text-muted">{t('result')}</h4>{/if}<p>{job.result}</p>{/if}</div>
    {#if job.folder && job.site_id && allowed('listFiles')}<div class="mb-3"><a class="btn btn-sm" href="/sites/{job.site_id}/files?path={encodeURIComponent(job.folder)}" onclick={() => jobsPanel.close()}><Icon name="folder" />{t('files')}</a></div>{/if}
    <LogView label={t('log', { title: job.title })} lines={log.map((line) => serverText(line, true))} class="min-h-48 flex-1" />
    {#if job.cancelable && allowed('cancelJob')}
      <div class="mt-3"><button type="button" class="btn btn-sm" disabled={cancelling} onclick={cancel}>{cancelling ? t('cancelling') : t('cancel')}</button></div>
    {/if}
  {/snippet}
</Load>
