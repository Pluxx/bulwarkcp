<script lang="ts">
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
  import CentralPage from '#lib/features/sites/central/CentralPage.svelte';
  import SiteTerminal from '#lib/features/sites/terminal/SiteTerminal.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed, feature } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';

  const t = messages('terminal', { title: 'Terminal', note: 'You always work as the user of one site, never as root.' });
</script>

{#if allowed('openTerminal')}
  <CentralPage title={t('title')} section="terminal" note={t('note')}>{#snippet children(_, site)}{#if site}<SiteTerminal {site} />{:else}<Skeleton class="h-48" />{/if}{/snippet}</CentralPage>
{:else}
  <PageHeader title={t('title')} />
  <Page>{#if !feature('terminal') && allowed('setFeature')}<FeatureGate name="terminal" icon="terminal" />{:else}<Forbidden />{/if}</Page>
{/if}
