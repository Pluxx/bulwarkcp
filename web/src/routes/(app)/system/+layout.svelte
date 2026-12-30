<script lang="ts">
  import { page } from '$app/state';
  import RestartNotice from '#lib/features/system/RestartNotice.svelte';
  import RestartServer from '#lib/features/system/RestartServer.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import Tabs from '#lib/ui/Tabs.svelte';
  import type { LayoutProps } from './$types';

  const t = messages('system', { title: 'System', services: 'Services', updates: 'Updates', components: 'Components', processes: 'Processes', ports: 'Ports', benchmark: 'Benchmark', cron: 'Cron', time: 'Time and swap', log: 'Log', repair: 'Repair', mail: 'Mail', quota: 'Storage limits' });
  let { children }: LayoutProps = $props();
</script>

{#snippet tabs()}
  <Tabs label={t('title')} current={page.url.pathname} items={[
    { id: '/system', href: '/system', label: t('services'), icon: 'server' as const },
    ...(allowed('listPackages') ? [{ id: '/system/updates', href: '/system/updates', label: t('updates'), icon: 'updates' as const }] : []),
    { id: '/system/components', href: '/system/components', label: t('components'), icon: 'components' as const },
    ...(allowed('setTime') ? [{ id: '/system/time', href: '/system/time', label: t('time'), icon: 'clock-cog' as const }] : []),
    ...(allowed('readSystemLog') ? [{ id: '/system/log', href: '/system/log', label: t('log'), icon: 'logs' as const }] : []),
    ...(allowed('getRepair') ? [{ id: '/system/repair', href: '/system/repair', label: t('repair'), icon: 'wrench' as const }] : []),
    ...(allowed('getMail') ? [{ id: '/system/mail', href: '/system/mail', label: t('mail'), icon: 'mail' as const }] : []),
    ...(allowed('getQuota') ? [{ id: '/system/storage-limits', href: '/system/storage-limits', label: t('quota'), icon: 'gauge' as const }] : []),
    { id: '/system/cron', href: '/system/cron', label: t('cron'), icon: 'calendar-time' as const },
    ...(allowed('listProcesses') ? [{ id: '/system/processes', href: '/system/processes', label: t('processes'), icon: 'cpu' as const }] : []),
    ...(allowed('listPorts') ? [{ id: '/system/ports', href: '/system/ports', label: t('ports'), icon: 'plug' as const }] : []),
    ...(allowed('listBenchmarks') ? [{ id: '/system/benchmark', href: '/system/benchmark', label: t('benchmark'), icon: 'gauge' as const }] : []),
  ]} />
{/snippet}
<PageHeader title={t('title')} tabs={allowed('getHardware') ? tabs : undefined}>
  {#snippet actions()}{#if allowed('scheduleReboot')}<RestartServer />{/if}{/snippet}
</PageHeader>
<Page>{#if allowed('getHardware')}<RestartNotice />{@render children()}{:else}<Forbidden />{/if}</Page>
