<script lang="ts">
  import { page } from '$app/state';
  import NoPanelBackup from '#lib/features/panel-backup/NoPanelBackup.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import Tabs from '#lib/ui/Tabs.svelte';
  import type { LayoutProps } from './$types';

  const t = messages('backups', { title: 'Backups', sites: 'Sites', targets: 'Targets', panel: 'This panel' });
  let { children }: LayoutProps = $props();
</script>

{#snippet tabs()}
  <Tabs label={t('title')} current={page.url.pathname} items={[
    { id: '/backups', href: '/backups', label: t('sites'), icon: 'globe' as const },
    { id: '/backups/targets', href: '/backups/targets', label: t('targets'), icon: 'archive' as const },
    ...(allowed('getPanelBackup') ? [{ id: '/backups/panel', href: '/backups/panel', label: t('panel'), icon: 'server' as const }] : []),
  ]} />
{/snippet}
<PageHeader title={t('title')} tabs={allowed('listBackupTargets') ? tabs : undefined} />
<Page>{#if allowed('getBackupPlan')}{#if page.url.pathname !== '/backups/panel'}<NoPanelBackup />{/if}{@render children()}{:else}<Forbidden />{/if}</Page>
