<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { appsOptions } from '#lib/features/apps/app.ts';
  import AppTable from '#lib/features/apps/AppTable.svelte';
  import { stacksOptions } from '#lib/features/docker/stack.ts';
  import StackTable from '#lib/features/docker/StackTable.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';

  const t = messages('docker.list', { title: 'Docker', create: 'Create stack', none: 'No stacks yet', noneText: 'A stack is one app with its containers, data and limits: a game server, a web app or your own Compose file.', choose: 'Choose an app', apps: 'Apps with a domain', stacks: 'Stacks' });
  const apps = createQuery(() => appsOptions());
  const query = createQuery(() => stacksOptions());
</script>

<PageHeader title={t('title')} count={query.data?.length}>
  {#snippet actions()}<a class="btn btn-sm btn-primary" href="/docker/new"><Icon name="plus" />{t('create')}</a>{/snippet}
</PageHeader>
<Page>
  {#if apps.isError}<ErrorState error={apps.error} retry={() => apps.refetch()} />{:else if apps.data?.length}
    <h2 class="text-[15px] font-semibold">{t('apps')}</h2>
    <AppTable apps={apps.data} />
    <h2 class="text-[15px] font-semibold">{t('stacks')}</h2>
  {/if}
  <Load {query}>
    {#snippet children(stacks)}
      <StackTable {stacks} apps={apps.data ?? []}>
        {#snippet empty()}<EmptyState icon="docker" title={t('none')} text={t('noneText')}><a class="btn" href="/docker/new">{t('choose')}</a></EmptyState>{/snippet}
      </StackTable>
    {/snippet}
  </Load>
</Page>
