<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import { linesOf } from './git.ts';

  type Change = Schemas['GitChange'];
  const t = messages('coding.change', {
    new: 'New', added: 'Added', changed: 'Changed', deleted: 'Deleted', conflict: 'Conflict', discard: 'Discard', discardOf: 'Discard: {path}', folder: 'A new folder. Open it in the file manager to look inside.',
    nothing: 'There is no text to show.', cut: 'The rest is left out, because the change is large.', plus: 'added', minus: 'removed', diff: 'Changes in {path}',
  });
  let { workspace, folder, change, fresh, ondiscard }: { workspace: number; folder: string; change: Change; /** There is no commit to compare with. */ fresh: boolean; ondiscard: () => void } = $props();
  const LOOK = { '+': 'bg-success/10', '-': 'bg-danger/10', '@': 'bg-surface-2 text-muted', ' ': '' } as const;
  let open = $state(false);
  const query = createQuery(() => ({
    queryKey: keys.workspaceGit(workspace, 'diff', folder, change.path, change.kind),
    queryFn: () => ok(api.GET('/coding/workspaces/{id}/git/diff', { params: { path: { id: workspace }, query: { folder, path: change.path, untracked: fresh || change.kind === 'new' } } })),
    enabled: open && !change.path.endsWith('/'),
  }));
</script>

<li class="grid gap-2 px-3 py-2">
  <div class="flex flex-wrap items-center gap-2">
    <button type="button" class="flex min-h-8 min-w-0 flex-1 basis-60 items-center gap-2 rounded-sm text-start" aria-expanded={open} onclick={() => (open = !open)}>
      <Icon name={open ? 'chevron-down' : 'chevron-right'} />
      <span class="min-w-0 font-mono text-xs break-all">{change.path}</span>
      <span class="badge {change.kind === 'conflict' ? 'badge-danger' : ''} ms-auto shrink-0">{t(change.kind)}</span>
    </button>
    {#if change.kind === 'new' || (!fresh && change.kind !== 'conflict')}<button type="button" class="btn btn-sm" aria-label={t('discardOf', { path: change.path })} onclick={ondiscard}>{t('discard')}</button>{/if}
  </div>
  {#if open && change.path.endsWith('/')}<p class="text-[13px] text-muted">{t('folder')}</p>
  {:else if open}
    <Load {query}>
      {#snippet children(diff)}
        {const lines = $derived(linesOf(diff.text))}
        {#if lines.length}
          <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
          <div class="log max-h-96 overflow-auto rounded-md border border-border bg-surface py-1 focus-visible:-outline-offset-2" role="region" aria-label={t('diff', { path: change.path })} tabindex="0">
            <div class="w-max min-w-full">
              {#each lines as { sign, text }, i (i)}<div class="flex px-3 whitespace-pre {LOOK[sign]}">{#if sign !== '@'}<span class="w-4 shrink-0 font-semibold" aria-hidden="true">{sign}</span>{/if}{#if sign === '+' || sign === '-'}<span class="sr-only">{sign === '+' ? t('plus') : t('minus')}: </span>{/if}<span>{text}</span></div>{/each}
            </div>
          </div>
          {#if diff.more}<p class="text-xs text-muted">{t('cut')}</p>{/if}
        {:else}<p class="text-[13px] text-muted">{t('nothing')}</p>{/if}
      {/snippet}
    </Load>
  {/if}
</li>
