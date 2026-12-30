<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import State from '#lib/ui/State.svelte';
  import { awake, type Workspace } from './queries.ts';
  import { removeWorkspace } from './remove.ts';

  const t = messages('coding.workspaces', {
    title: 'Workspaces', text: 'A workspace has its own user and folder. Nothing in it sees the sites, the databases or another workspace.', none: 'No workspace yet', noneText: 'Create one for a project, or one for all projects that may see each other.', create: 'Create workspace',
    empty: 'no console', consoles: 'one console|{count} consoles', running: '{count} awake', deleting: 'Deleting', remove: 'Delete {name}',
  });
  let { workspaces, oncreate }: { workspaces: Workspace[]; oncreate: () => void } = $props();
</script>

<section class="grid gap-3" aria-labelledby="coding-workspaces">
  <div>
    <h2 id="coding-workspaces" class="text-[15px] font-semibold">{t('title')}</h2>
    <p class="text-[13px] text-muted">{t('text')}</p>
  </div>
  <div class="card">
    {#if workspaces.length}
      <ul class="divide-y divide-border">
        {#each workspaces as workspace (workspace.id)}
          {const running = $derived(awake([workspace]).length)}
          <li class="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2.5">
            <div class="min-w-0 flex-1 basis-48">
              {#if workspace.state === 'ready'}<a class="link font-medium" href="/coding/{workspace.id}">{workspace.name}</a>{:else}<span class="font-medium">{workspace.name}</span>{/if}
              <p class="text-xs text-muted">{workspace.consoles.length ? t('consoles', { count: workspace.consoles.length }) : t('empty')}{running ? `, ${t('running', { count: running })}` : ''}</p>
              {#if workspace.last_error}<p class="text-xs text-danger">{workspace.last_error}</p>{/if}
            </div>
            {#if workspace.state !== 'ready'}<State state={workspace.state} label={workspace.state === 'deleting' ? t('deleting') : undefined} />{/if}
            <button type="button" class="btn btn-sm btn-ghost btn-icon" aria-label={t('remove', { name: workspace.name })} onclick={() => removeWorkspace(workspace)}><Icon name="trash" /></button>
          </li>
        {/each}
      </ul>
    {:else}
      <EmptyState icon="terminal-ai" title={t('none')} text={t('noneText')}><button type="button" class="btn btn-sm" onclick={oncreate}>{t('create')}</button></EmptyState>
    {/if}
  </div>
</section>
