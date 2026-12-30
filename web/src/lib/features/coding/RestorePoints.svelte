<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { dateTime } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import Load from '#lib/ui/Load.svelte';
  import Section from '#lib/ui/Section.svelte';

  const t = messages('coding.points', {
    title: 'Restore points', text: 'The files of the project as they were. One is kept whenever a console starts, so you can take back what an agent did. Files that .gitignore leaves out are not included.',
    keep: 'Keep now', none: 'There is no restore point yet.', hand: 'By hand', start: 'Before a console started', back: 'Before going back', restore: 'Go back', restoreOf: 'Go back to {time}',
    question: 'Go back to {time}?', warning: 'All files of the project become as they were. How they are now is kept as a restore point first. Commits stay. Stop agents that work in this project before.',
  });
  let { workspace, folder, onrestored }: { workspace: number; folder: string; onrestored: () => Promise<unknown> } = $props();
  const params = $derived({ path: { id: workspace } });
  const query = createQuery(() => ({
    queryKey: keys.workspaceGit(workspace, 'points', folder), queryFn: () => ok(api.GET('/coding/workspaces/{id}/git/points', { params: { ...params, query: { folder } } })),
  }));
  let busy = $state(false);

  async function run(action: () => Promise<unknown>) {
    busy = true;
    await attempt(action);
    await onrestored();
    busy = false;
  }
  const keep = () => run(() => ok(api.POST('/coding/workspaces/{id}/git/points', { params, body: { folder } })));
  async function restore(number: number, time: string) {
    const project = folder;
    if (!(await confirmAction({ title: t('question', { time }), body: t('warning'), action: t('restore'), danger: true }))) return;
    await run(() => ok(api.POST('/coding/workspaces/{id}/git/restore', { params, body: { folder: project, number } })));
  }
</script>

<Section title={t('title')} text={t('text')}>
  {#snippet actions()}<button type="button" class="btn btn-sm" disabled={busy} onclick={keep}>{t('keep')}</button>{/snippet}
  <Load {query}>
    {#snippet children(points)}
      {#if points.length}
        <ul class="card max-h-80 divide-y divide-border overflow-y-auto" aria-label={t('title')}>
          {#each points as { number, at, reason } (number)}
            {const time = $derived(dateTime(at))}
            <li class="flex flex-wrap items-center gap-2 px-3 py-2 text-[13px]">
              <span class="font-medium">{time}</span><span class="me-auto text-muted">{t(reason)}</span>
              <button type="button" class="btn btn-sm" disabled={busy} aria-label={t('restoreOf', { time })} onclick={() => restore(number, time)}>{t('restore')}</button>
            </li>
          {/each}
        </ul>
      {:else}<p class="text-[13px] text-muted">{t('none')}</p>{/if}
    {/snippet}
  </Load>
</Section>
