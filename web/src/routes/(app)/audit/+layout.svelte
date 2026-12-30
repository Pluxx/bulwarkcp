<script lang="ts">
  import { page } from '$app/state';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import Tabs from '#lib/ui/Tabs.svelte';
  import type { LayoutProps } from './$types';

  const t = messages('audit.page', { title: 'Audit log', history: 'History of settings', tabs: 'Parts of this page' });
  let { children }: LayoutProps = $props();
  const history = $derived(page.url.pathname === '/audit/history');
</script>

{#snippet tabs()}
  <Tabs label={t('tabs')} current={page.url.pathname} items={[
    { id: '/audit', href: '/audit', label: t('title'), icon: 'clipboard-list' },
    { id: '/audit/history', href: '/audit/history', label: t('history'), icon: 'history' },
  ]} />
{/snippet}
<PageHeader title={history ? t('history') : t('title')} tabs={allowed('listAudit') && allowed('listRevisions') ? tabs : undefined} />
<Page>{@render children()}</Page>
