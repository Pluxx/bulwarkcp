<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { sitesOptions } from '#lib/features/sites/queries.ts';
  import TrashTable from '#lib/features/sites/TrashTable.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import Load from '#lib/ui/Load.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';

  const t = messages('sites.trash', { title: 'Trash', sites: 'Sites' });
  const query = createQuery(() => sitesOptions(true));
</script>

<PageHeader title={t('title')} count={query.data?.length} parents={[{ label: t('sites'), href: '/sites' }]} />
<Page><Load {query} rows={3}>{#snippet children(sites)}<TrashTable {sites} />{/snippet}</Load></Page>
