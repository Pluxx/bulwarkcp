<script lang="ts">
  import { page } from '$app/state';
  import StopAll from '#lib/features/agents/StopAll.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed, can, feature } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import Tabs from '#lib/ui/Tabs.svelte';
  import type { LayoutProps } from './$types';

  const t = messages('agents.layout', { title: 'AI & agents', changes: 'Proposed changes', agents: 'Agents', activity: 'Activity', settings: 'Assistant settings' });
  let { children }: LayoutProps = $props();
</script>

{#snippet tabs()}
  <Tabs label={t('title')} current={page.url.pathname} items={[
    { id: '/agents', href: '/agents', label: t('changes'), icon: 'list-checks' as const },
    ...(allowed('listAgents') ? [{ id: '/agents/access', href: '/agents/access', label: t('agents'), icon: 'bot' as const }, { id: '/agents/activity', href: '/agents/activity', label: t('activity'), icon: 'activity' as const }] : []),
    ...(feature('assistant') ? [{ id: '/agents/settings', href: '/agents/settings', label: t('settings'), icon: 'sparkles' as const }] : []),
  ]} />
{/snippet}
<PageHeader title={t('title')} tabs={can('developer') ? tabs : undefined}>
  {#snippet actions()}{#if can('developer')}<StopAll />{/if}{/snippet}
</PageHeader>
<Page>{#if can('developer')}{@render children()}{:else}<Forbidden />{/if}</Page>
