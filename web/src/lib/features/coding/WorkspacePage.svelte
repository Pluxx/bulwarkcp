<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { goto } from '$app/navigation';
  import { messages } from '#lib/i18n/index.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import SubTabs from '#lib/ui/SubTabs.svelte';
  import AddConsole from './AddConsole.svelte';
  import ConsoleView from './ConsoleView.svelte';
  import { codingOptions, consoleName } from './queries.ts';
  import { removeWorkspace } from './remove.ts';

  const t = messages('coding.workspace', { coding: 'Agents', add: 'Add console', remove: 'Delete workspace', consoles: 'Consoles', none: 'No console yet', noneText: 'A console keeps its program running while you are away. Start with a shell to clone a project, or with an agent.', gone: 'This workspace doesn’t exist, or it isn’t ready yet.' });
  let { id }: { id: number } = $props();
  const query = createQuery(() => codingOptions());
  const workspace = $derived(query.data?.workspaces.find((one) => one.id === id && one.state === 'ready'));
  let adding = $state(false);
  let current = $state<string>();
  async function remove() {
    if (workspace && (await removeWorkspace(workspace))) await goto('/coding');
  }
</script>

<PageHeader title={workspace?.name ?? t('coding')} parents={[{ label: t('coding'), href: '/coding' }]}>
  {#snippet actions()}
    {#if workspace}
      <button type="button" class="btn btn-sm" onclick={remove}><Icon name="trash" />{t('remove')}</button>
      <button type="button" class="btn btn-sm btn-primary" onclick={() => (adding = true)}><Icon name="plus" />{t('add')}</button>
    {/if}
  {/snippet}
</PageHeader>
<Page>
  <Load {query}>
    {#snippet children({ tools })}
      {#if !workspace}
        <p class="text-[13px] text-muted">{t('gone')}</p>
      {:else if workspace.consoles.length}
        <SubTabs label={t('consoles')} items={workspace.consoles.map((console) => ({ id: String(console.id), label: consoleName(tools, console) }))} bind:current>
          {#snippet children(tab)}
            {const console = $derived(workspace.consoles.find((one) => String(one.id) === tab))}
            {#key tab}{#if console}<ConsoleView {console} {tools} />{/if}{/key}
          {/snippet}
        </SubTabs>
      {:else}
        <div class="card"><EmptyState icon="terminal" title={t('none')} text={t('noneText')}><button type="button" class="btn btn-sm" onclick={() => (adding = true)}>{t('add')}</button></EmptyState></div>
      {/if}
    {/snippet}
  </Load>
</Page>
{#if adding && workspace && query.data}<AddConsole {workspace} tools={query.data.tools} onadded={(added) => (current = String(added))} onclose={() => (adding = false)} />{/if}
