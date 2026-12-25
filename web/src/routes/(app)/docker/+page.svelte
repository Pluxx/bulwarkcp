<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { stacksOptions } from '#lib/features/docker/stack.ts';
  import StackTable from '#lib/features/docker/StackTable.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';

  const t = messages('docker.list', { title: 'Docker', create: 'Create stack', none: 'No stacks yet', noneText: 'A stack is one app with its containers, data and limits: a game server, a web app or your own Compose file.', choose: 'Choose an app' });
  const query = createQuery(() => stacksOptions());
</script>

<PageHeader title={t('title')} count={query.data?.length}>
  {#snippet actions()}<a class="btn btn-sm btn-primary" href="/docker/new"><Icon name="plus" />{t('create')}</a>{/snippet}
</PageHeader>
<Page>
  <Load {query}>
    {#snippet children(stacks)}
      <StackTable {stacks}>
        {#snippet empty()}<EmptyState icon="container" title={t('none')} text={t('noneText')}><a class="btn" href="/docker/new">{t('choose')}</a></EmptyState>{/snippet}
      </StackTable>
    {/snippet}
  </Load>
</Page>
