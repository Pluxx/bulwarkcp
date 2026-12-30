<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { messages } from '#lib/i18n/index.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import SubTabs from '#lib/ui/SubTabs.svelte';
  import AddConsole from './AddConsole.svelte';
  import CloneProject from './CloneProject.svelte';
  import ConsoleView from './ConsoleView.svelte';
  import DiskUse from './DiskUse.svelte';
  import ProjectKeys from './ProjectKeys.svelte';
  import PushSwitch from './PushSwitch.svelte';
  import { awake, codingOptions, consoleName, nextAwake } from './queries.ts';
  import { removeWorkspace } from './remove.ts';
  import { highest } from './usage.ts';

  const t = messages('coding.workspace', { coding: 'Agents', add: 'Add console', files: 'Files', board: 'Board', changes: 'Git changes', clone: 'Clone project', keys: 'Deploy keys', settings: 'Settings', remove: 'Delete workspace', consoles: 'Consoles', none: 'No console yet', noneText: 'A console keeps its program running while you are away. Start with a shell to clone a project, or with an agent.', gone: 'This workspace doesn’t exist, or it isn’t ready yet.', switch: 'Ctrl+Shift+← or → switches between the consoles that are awake, and so does Ctrl+Alt unless your desktop uses it.' });
  let { id }: { id: number } = $props();
  // The usage of a subscription changes without an event.
  const query = createQuery(() => ({ ...codingOptions(), refetchInterval: ({ state }) => (state.data?.workspaces.some((one) => one.id === id && awake([one]).length) ? 60_000 : false) }));
  const workspace = $derived(query.data?.workspaces.find((one) => one.id === id && one.state === 'ready'));
  let adding = $state(false);
  let showKeys = $state(false);
  let cloning = $state(false);
  let current = $state<string>();
  /** Reached with the keys or a link: it opens at once if it is awake. */
  let switchedTo = $state(page.url.searchParams.get('console') ?? undefined);
  const several = $derived(workspace !== undefined && awake([workspace]).length > 1);
  function switchConsole(event: KeyboardEvent) {
    const step = event.key === 'ArrowRight' ? 1 : event.key === 'ArrowLeft' ? -1 : undefined;
    if (!step || !several || !event.ctrlKey || event.metaKey || event.altKey === event.shiftKey) return;
    const target = event.target as Element;
    if (target.closest('dialog, input, select, textarea:not(.xterm-helper-textarea)')) return; // there, the keys select words
    const { consoles } = workspace!;
    const next = nextAwake(consoles, Number(current ?? consoles[0]!.id), step);
    if (next === undefined) return;
    event.preventDefault();
    event.stopPropagation(); // the program in the console doesn't get them
    current = switchedTo = String(next);
  }
  /** The console that a click on a notification asked for, and how often. */
  let called = $state.raw({ console: '', times: 0 });
  $effect(() => {
    const open = ({ data }: MessageEvent<{ console?: number } | null>) => {
      if (!workspace?.consoles.some((one) => one.id === data?.console)) return;
      current = String(data!.console);
      called = { console: current, times: called.times + 1 };
    };
    navigator.serviceWorker?.addEventListener('message', open);
    return () => navigator.serviceWorker?.removeEventListener('message', open);
  });
  async function remove() {
    if (workspace && (await removeWorkspace(workspace))) await goto('/coding');
  }
</script>

<svelte:window onkeydowncapture={switchConsole} />
<PageHeader title={workspace?.name ?? t('coding')} note={highest(workspace?.consoles ?? [])} parents={[{ label: t('coding'), href: '/coding' }]}>
  {#snippet actions()}
    {#if workspace}
      {#if workspace.board}<a class="btn btn-sm" href="/coding/{id}/board"><Icon name="layout-dashboard" />{t('board')}</a>{/if}
      <a class="btn btn-sm" href="/coding/{id}/files"><Icon name="folder" />{t('files')}</a>
      <a class="btn btn-sm" href="/coding/{id}/changes"><Icon name="git-branch" />{t('changes')}</a>
      <button type="button" class="btn btn-sm" onclick={() => (cloning = true)}><Icon name="download" />{t('clone')}</button>
      <button type="button" class="btn btn-sm" onclick={() => (showKeys = true)}><Icon name="key" />{t('keys')}</button>
      <a class="btn btn-sm" href="/coding/{id}/settings"><Icon name="settings" />{t('settings')}</a>
      <button type="button" class="btn btn-sm" onclick={remove}><Icon name="trash" />{t('remove')}</button>
      <button type="button" class="btn btn-sm btn-primary" onclick={() => (adding = true)}><Icon name="plus" />{t('add')}</button>
    {/if}
  {/snippet}
</PageHeader>
<Page>
  {#if workspace}<PushSwitch />{/if}
  <Load {query}>
    {#snippet children({ tools })}
      {#if !workspace}
        <p class="text-[13px] text-muted">{t('gone')}</p>
      {:else if workspace.consoles.length}
        <SubTabs label={t('consoles')} items={workspace.consoles.map((console) => ({ id: String(console.id), label: [consoleName(tools, console), highest([console])].filter(Boolean).join(' · ') }))} param="console" bind:current>
          {#snippet children(tab)}
            {const console = $derived(workspace.consoles.find((one) => String(one.id) === tab))}
            {#key tab}{#if console}<ConsoleView {console} {workspace} {tools} opened={tab === switchedTo && console.awake} call={tab === called.console ? called.times : 0} />{/if}{/key}
          {/snippet}
        </SubTabs>
        {#if several}<p class="text-xs text-subtle pointer-coarse:hidden">{t('switch')}</p>{/if}
      {:else}
        <div class="card"><EmptyState icon="terminal" title={t('none')} text={t('noneText')}><button type="button" class="btn btn-sm" onclick={() => (adding = true)}>{t('add')}</button></EmptyState></div>
      {/if}
    {/snippet}
  </Load>
  {#if workspace}<DiskUse workspace={id} />{/if}
</Page>
{#if adding && workspace && query.data}<AddConsole {workspace} tools={query.data.tools} onadded={(added) => (current = String(added))} onclose={() => (adding = false)} />{/if}
{#if cloning && workspace}<CloneProject {workspace} onclose={() => (cloning = false)} />{/if}
{#if showKeys && workspace}<ProjectKeys {workspace} onclose={() => (showKeys = false)} />{/if}
