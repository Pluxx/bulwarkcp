<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { onEvent } from '#lib/events/index.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Section from '#lib/ui/Section.svelte';
  import State from '#lib/ui/State.svelte';
  import { rebuildOptions, rebuildState, type RebuildItem } from './queries.ts';

  const t = messages('panelBackup.rebuild', {
    title: 'Still to be set up on this server', text: 'The panel came back from a backup and knows these parts, but they don’t exist here yet. Sites and stacks are set up one after another from their own backups.',
    progress: '{done} of {total} are set up', component: 'Component', site: 'Site', stack: 'Stack', skipped: 'Left out', start: 'Set up all', retry: 'Set up the rest', leave: 'Leave the rest', close: 'Close this list',
    leaveTitle: 'Leave the rest as it is?', leaveBody: 'This list disappears. What is not set up stays in the panel but does not work until you restore it yourself.',
  });
  const query = createQuery(rebuildOptions);
  const items = $derived(query.data ?? []);
  const progress = $derived(rebuildState(items));
  const STATES: Record<RebuildItem['state'], string> = { waiting: 'queued', running: 'running', done: 'done', failed: 'failed', skipped: 'none' };

  // One job sets up everything, and only these events tell that it has got to the next entry.
  let job = 0;
  $effect(() => {
    const refresh = () => void (items.length && query.refetch({ cancelRefetch: false }));
    const stop = [...(['job', 'site', 'stack', 'system'] as const).map((type) => onEvent(type, refresh)), onEvent('job.log', ({ data }) => data.id === job && refresh())];
    return () => stop.forEach((end) => end());
  });
  const start = () => attempt(async () => {
    job = await startJob(ok(api.POST('/panel-rebuild')));
    await query.refetch();
  });
  async function leave() {
    if (progress.open && !(await confirmAction({ title: t('leaveTitle'), body: t('leaveBody'), action: t('leave'), danger: true }))) return;
    await attempt(async () => {
      await ok(api.DELETE('/panel-rebuild'));
      await queryClient.invalidateQueries({ queryKey: keys.panelRebuild });
    });
  }
</script>

{#if items.length}
  <Section title={t('title')} text={t('text')}>
    <div class="flex flex-wrap items-center gap-2 border-t border-border px-4 py-3">
      <div class="min-w-0 flex-1 basis-48">
        <p class="text-[13px]" role="status">{t('progress', { done: progress.settled, total: items.length })}</p>
        <progress class="meter max-w-sm" max={items.length} value={progress.settled} aria-label={t('title')}></progress>
      </div>
      {#if !progress.running}
        {#if allowed('endPanelRebuild')}<button type="button" class="btn btn-sm" onclick={leave}>{progress.open ? t('leave') : t('close')}</button>{/if}
        {#if progress.open && allowed('startPanelRebuild')}<button type="button" class="btn btn-sm btn-primary" onclick={start}>{progress.settled || progress.failed ? t('retry') : t('start')}</button>{/if}
      {/if}
    </div>
    <ul class="divide-y divide-border border-t border-border">
      {#each items as item (item.id)}
        <li class="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2 text-[13px]">
          <div class="min-w-0 flex-1 basis-48"><span class="font-medium break-words">{item.name}</span> <span class="text-muted">{t(item.kind)}</span>{#if item.error}<p class="text-xs break-words text-danger">{item.error}</p>{/if}</div>
          <State state={STATES[item.state]} label={item.state === 'skipped' ? t('skipped') : undefined} />
        </li>
      {/each}
    </ul>
  </Section>
{/if}
