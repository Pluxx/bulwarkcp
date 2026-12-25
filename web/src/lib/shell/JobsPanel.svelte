<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import JobView from '#lib/features/jobs/JobView.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { jobsPanel } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import { leave } from '#lib/ui/motion.ts';
  import JobState from '#lib/features/jobs/JobState.svelte';
  import Time from '#lib/ui/Time.svelte';

  const t = messages('jobs.panel', { title: 'Jobs', close: 'Close jobs', back: 'All jobs', history: 'Job history', none: 'No jobs yet', noneText: 'Slow work such as creating a site shows up here with its log.' });
  const jobs = createQuery(() => ({ queryKey: keys.jobs.list(), queryFn: () => ok(api.GET('/jobs')) }));
  const RECENT = 12; // fits most windows without a scrollbar of its own; the history has the rest

  function focusPanel(panel: HTMLElement) {
    const before = document.activeElement;
    panel.focus();
    const giveBack = () => {
      if (panel.contains(document.activeElement) && before instanceof HTMLElement && before.isConnected) before.focus();
    };
    panel.addEventListener('outrostart', giveBack);
    return giveBack;
  }
</script>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<aside class="side-panel" aria-label={t('title')} tabindex="-1" {@attach focusPanel} out:leave|global={{ x: 24 }} onkeydown={(event) => event.key === 'Escape' && jobsPanel.close()}>
  <header class="flex h-14 shrink-0 items-center gap-1 border-b border-border ps-3 pe-2">
    {#if jobsPanel.selected !== undefined}
      <button type="button" class="btn btn-ghost btn-sm -ms-1.5" onclick={() => jobsPanel.show()}><Icon name="arrow-left" />{t('back')}</button>
    {:else}
      <h2 class="text-[15px] font-semibold">{t('title')}</h2>
      <a href="/jobs" class="link ms-3 text-[13px]" onclick={() => jobsPanel.close()}>{t('history')}</a>
    {/if}
    <button type="button" class="btn btn-ghost btn-sm btn-icon ms-auto" aria-label={t('close')} onclick={() => jobsPanel.close()}><Icon name="x" /></button>
  </header>
  {#if jobsPanel.selected !== undefined}
    {#key jobsPanel.selected}<div class="flex min-h-0 flex-1 flex-col p-3"><JobView id={jobsPanel.selected} /></div>{/key}
  {:else}
    <div class="min-h-0 flex-1 overflow-y-auto">
      <Load query={jobs}>
        {#snippet children(list)}
          {#if list.length === 0}<EmptyState icon="layers" title={t('none')} text={t('noneText')} />{/if}
          <ul class="divide-y divide-border">
            {#each list.slice(0, RECENT) as job (job.id)}
              <li>
                <button type="button" class="flex w-full items-center gap-3 px-3 py-2 text-start hover:bg-surface-3 focus-visible:-outline-offset-2" onclick={() => jobsPanel.show(job.id)}>
                  <span class="min-w-0 flex-1"><span class="block truncate text-[13px] font-medium">{job.title}</span><span class="text-xs text-subtle"><Time at={job.created_at} /> · {job.actor}</span></span>
                  <JobState {job} />
                </button>
              </li>
            {/each}
          </ul>
        {/snippet}
      </Load>
    </div>
  {/if}
</aside>
