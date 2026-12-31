<script lang="ts">
  import { page } from '$app/state';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed, mayCall } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import Tabs from '#lib/ui/Tabs.svelte';
  import type { LayoutProps } from './$types';

  const t = messages('security', { title: 'Security', audit: 'Audit log', checks: 'Checks', ssh: 'SSH', vpn: 'VPN', attacks: 'Attack map' });
  let { children }: LayoutProps = $props();
  const items = $derived([
    { id: '/security', href: '/security', label: t('checks'), icon: 'shield' as const },
    ...(allowed('getSsh') ? [{ id: '/security/ssh', href: '/security/ssh', label: t('ssh'), icon: 'key' as const }] : []),
    ...(allowed('getVpn') ? [{ id: '/security/vpn', href: '/security/vpn', label: t('vpn'), icon: 'vpn' as const }] : []),
    // Also while the feature is off: the page then says what it does and has the switch.
    ...(mayCall('getAttacks') ? [{ id: '/security/attacks', href: '/security/attacks', label: t('attacks'), icon: 'map' as const }] : []),
  ]);
</script>

{#snippet tabs()}<Tabs label={t('title')} current={page.url.pathname} {items} />{/snippet}
<PageHeader title={t('title')} tabs={items.length > 1 ? tabs : undefined}>
  {#snippet actions()}{#if allowed('listAudit')}<a class="btn btn-sm" href="/audit">{t('audit')}</a>{/if}{/snippet}
</PageHeader>
<Page>{#if allowed('getSecurityReport')}{@render children()}{:else}<Forbidden />{/if}</Page>
