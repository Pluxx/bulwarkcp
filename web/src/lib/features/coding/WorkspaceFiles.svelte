<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { onEvent } from '#lib/events/index.svelte.ts';
  import FileBrowser from '#lib/features/sites/files/FileBrowser.svelte';
  import { workspaceFiles } from '#lib/features/sites/files/source.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { isOver } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import { codingOptions } from './queries.ts';

  const t = messages('coding.files', { coding: 'Agents', title: 'Files', consoles: 'Consoles', gone: 'This workspace doesn’t exist, or it isn’t ready yet.' });
  let { id }: { id: number } = $props();
  const query = createQuery(() => codingOptions());
  const workspace = $derived(query.data?.workspaces.find((one) => one.id === id && one.state === 'ready'));
  // Jobs that pack or unpack don't name their workspace, and nothing else tells what they changed.
  $effect(() => onEvent('job', ({ data }) => {
    if (!data.site_id && data.kind.startsWith('file') && isOver(data.state)) void queryClient.invalidateQueries({ queryKey: keys.workspaceFiles(id) });
  }));
</script>

<PageHeader title={t('title')} parents={[{ label: t('coding'), href: '/coding' }, ...(workspace ? [{ label: workspace.name, href: `/coding/${id}` }] : [])]}>
  {#snippet actions()}
    {#if workspace}<a class="btn btn-sm" href="/coding/{id}"><Icon name="terminal" />{t('consoles')}</a>{/if}
  {/snippet}
</PageHeader>
<Page>
  <Load {query}>
    {#snippet children()}
      {#if workspace}
        <FileBrowser source={workspaceFiles(id)} />
      {:else}
        <p class="text-[13px] text-muted">{t('gone')}</p>
      {/if}
    {/snippet}
  </Load>
</Page>
