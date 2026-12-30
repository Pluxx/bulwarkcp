<script lang="ts">
  import { page } from '$app/state';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import Tabs from '#lib/ui/Tabs.svelte';
  import type { LayoutProps } from './$types';

  const t = messages('certificates', { title: 'Certificates', dns: 'DNS accounts' });
  let { children }: LayoutProps = $props();
</script>

{#snippet tabs()}
  <Tabs label={t('title')} current={page.url.pathname} items={[
    { id: '/certificates', href: '/certificates', label: t('title'), icon: 'certificate' },
    { id: '/certificates/dns-accounts', href: '/certificates/dns-accounts', label: t('dns'), icon: 'world-cog' },
  ]} />
{/snippet}
<PageHeader title={t('title')} tabs={allowed('listDnsAccounts') ? tabs : undefined} />
<Page>{#if allowed('listCertificates')}{@render children()}{:else}<Forbidden />{/if}</Page>
