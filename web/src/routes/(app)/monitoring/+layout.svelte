<script lang="ts">
  import { page } from '$app/state';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed, feature } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import Tabs from '#lib/ui/Tabs.svelte';
  import type { LayoutProps } from './$types';

  const t = messages('monitoring', { title: 'Monitoring', server: 'Server', alerts: 'Alerts', uptime: 'Uptime', channels: 'Notification channels', logCheck: 'Log check', disks: 'Disks' });
  let { children }: LayoutProps = $props();
</script>

{#snippet tabs()}
  <Tabs label={t('title')} current={page.url.pathname} items={[
    { id: '/monitoring', href: '/monitoring', label: t('server'), icon: 'gauge' as const },
    { id: '/monitoring/alerts', href: '/monitoring/alerts', label: t('alerts'), icon: 'bell' as const },
    ...(feature('uptime') ? [{ id: '/monitoring/uptime', href: '/monitoring/uptime', label: t('uptime'), icon: 'heartbeat' as const }] : []),
    ...(allowed('listDiskHealth') ? [{ id: '/monitoring/disks', href: '/monitoring/disks', label: t('disks'), icon: 'hard-drive' as const }] : []),
    ...(allowed('getLogCheck') ? [{ id: '/monitoring/log-check', href: '/monitoring/log-check', label: t('logCheck'), icon: 'report-search' as const }] : []),
    ...(allowed('listChannels') ? [{ id: '/monitoring/channels', href: '/monitoring/channels', label: t('channels'), icon: 'send' as const }] : []),
  ]} />
{/snippet}
<PageHeader title={t('title')} tabs={allowed('getMetrics') ? tabs : undefined} />
<Page>{#if allowed('getMetrics')}{@render children()}{:else}<Forbidden />{/if}</Page>
