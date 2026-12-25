<script lang="ts">
  import { page } from '$app/state';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import Tabs from '#lib/ui/Tabs.svelte';
  import type { LayoutProps } from './$types';

  const t = messages('backups', { title: 'Backups', sites: 'Sites', targets: 'Targets' });
  let { children }: LayoutProps = $props();
</script>

{#snippet tabs()}
  <Tabs label={t('title')} current={page.url.pathname} items={[
    { id: '/backups', href: '/backups', label: t('sites'), icon: 'globe' },
    { id: '/backups/targets', href: '/backups/targets', label: t('targets'), icon: 'archive' },
  ]} />
{/snippet}
<PageHeader title={t('title')} tabs={allowed('listBackupTargets') ? tabs : undefined} />
<Page>{#if allowed('getBackupPlan')}{@render children()}{:else}<Forbidden />{/if}</Page>
