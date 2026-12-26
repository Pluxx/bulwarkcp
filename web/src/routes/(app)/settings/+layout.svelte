<script lang="ts">
  import { page } from '$app/state';
  import HistoryLink from '#lib/features/history/HistoryLink.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import Tabs from '#lib/ui/Tabs.svelte';
  import type { LayoutProps } from './$types';

  const t = messages('settings', { title: 'Settings', general: 'General', access: 'Access', features: 'Features', forbidden: 'Only admins can open the settings' });
  let { children }: LayoutProps = $props();
</script>

{#snippet tabs()}
  <Tabs label={t('title')} current={page.url.pathname} items={[
    { id: '/settings', href: '/settings', label: t('general'), icon: 'sliders' },
    { id: '/settings/access', href: '/settings/access', label: t('access'), icon: 'lock' },
    { id: '/settings/features', href: '/settings/features', label: t('features'), icon: 'toggle' },
  ]} />
{/snippet}
<PageHeader title={t('title')} tabs={allowed('getSettings') ? tabs : undefined}>
  {#snippet actions()}{#if allowed('getSettings') && page.url.pathname !== '/settings/features'}<HistoryLink kind="settings" />{/if}{/snippet}
</PageHeader>
<Page>{#if allowed('getSettings')}{@render children()}{:else}<EmptyState icon="lock" title={t('forbidden')} />{/if}</Page>
