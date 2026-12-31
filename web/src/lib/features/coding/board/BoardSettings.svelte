<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Switch from '#lib/ui/Switch.svelte';
  import { boardOptions, codingOptions, type Workspace } from '../queries.ts';
  import { refreshBoard } from './actions.ts';
  import { sourceName, type Source } from './board.ts';
  import SourceForm from './SourceForm.svelte';

  const t = messages('coding.board.settings', {
    title: 'Board', textAll: 'Tasks for agents at a glance: what is to do, at work, waits for you, and done. Tasks can come from GitHub, GitLab and Trello.', toggle: 'Use the board', kept: 'Switched off, it disappears. Its tasks and connections are kept.', open: 'Open the board',
    linked: 'Connections', noneYet: 'None. Connect a repository or a Trello board to get tasks from it.', key: 'with a key', noKey: 'without a key', connect: 'Connect GitHub, GitLab or Trello', full: 'More than 10 aren’t possible. Disconnect one first.', remove: 'Disconnect', removeName: 'Disconnect {name}',
    removeTitle: 'Disconnect {name}?', removeText: 'Its key is deleted here. Tasks from its issues stay, but they get no link for a pull request any more. Delete the key at GitHub or GitLab as well.', removeTrello: 'Its key and token are deleted here. Tasks from its cards stay. Revoke the token in your Trello account as well.',
  });
  /** As in the API. */
  const MOST = 10;
  let { workspace: id }: { workspace: number } = $props();
  const coding = createQuery(() => codingOptions());
  const workspace = $derived(coding.data?.workspaces.find((one) => one.id === id && one.state === 'ready'));
  const board = createQuery(() => ({ ...boardOptions(id), enabled: workspace?.board === true }));
  let busy = $state(false);
  let connecting = $state(false);
  let add = $state<HTMLButtonElement>();
  async function set(enabled: boolean) {
    busy = true;
    await attempt(() => ok(api.PUT('/coding/workspaces/{id}/board', { params: { path: { id } }, body: { enabled } })));
    await refreshBoard();
    busy = false;
  }
  async function disconnect(source: Source) {
    if (!(await confirmAction({ title: t('removeTitle', { name: sourceName(source) }), body: t(source.kind === 'trello' ? 'removeTrello' : 'removeText'), action: t('remove'), danger: true }))) return;
    if (!(await attempt(() => ok(api.DELETE('/coding/sources/{id}', { params: { path: { id: source.id } } }))))) return;
    await refreshBoard();
    add?.focus(); // the button that was used is gone
  }
</script>

{#snippet connections(space: Workspace)}
  <Load query={board} rows={2}>
    {#snippet children({ cards, sources })}
      <div class="grid gap-2 border-t border-border px-4 py-3">
        <h3 class="text-[13px] font-semibold">{t('linked')}</h3>
        {#if sources.length}
          <ul class="divide-y divide-border">
            {#each sources as source (source.id)}
              {const name = $derived(sourceName(source))}
              <li class="flex flex-wrap items-center gap-x-3 gap-y-1 py-2 text-[13px]">
                <div class="min-w-0 flex-1 basis-48"><p class="[overflow-wrap:anywhere]">{name}</p><p class="text-xs text-muted">{source.folder}, {t(source.has_key ? 'key' : 'noKey')}</p></div>
                <button type="button" class="btn btn-sm" aria-label={t('removeName', { name })} onclick={() => disconnect(source)}><Icon name="offline" />{t('remove')}</button>
              </li>
            {/each}
          </ul>
        {:else}<p class="text-[13px] text-muted">{t('noneYet')}</p>{/if}
        {#if sources.length < MOST}<div><button type="button" class="btn btn-sm" bind:this={add} onclick={() => (connecting = true)}><Icon name="link" />{t('connect')}</button></div>
        {:else}<p class="text-xs text-muted">{t('full')}</p>{/if}
      </div>
      {#if connecting}<SourceForm workspace={space} {cards} onsaved={() => (connecting = false)} onclose={() => (connecting = false)} />{/if}
    {/snippet}
  </Load>
{/snippet}

<Section title={t('title')} text={t('textAll')}>
  {#snippet actions()}{#if workspace}<Switch label={t('toggle')} checked={workspace.board} disabled={busy} onchange={set} />{/if}{/snippet}
  <Load query={coding} rows={1}>
    {#snippet children()}
      <div class="flex flex-wrap items-center gap-x-3 gap-y-2 px-4 py-3">
        <p class="min-w-0 flex-1 basis-48 text-[13px] text-muted">{t('kept')}</p>
        {#if workspace?.board}<a class="btn btn-sm" href="/coding/{id}/board"><Icon name="layout-dashboard" />{t('open')}</a>{/if}
      </div>
      {#if workspace?.board}{@render connections(workspace)}{/if}
    {/snippet}
  </Load>
</Section>
