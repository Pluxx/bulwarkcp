<script lang="ts">
  import ConnectApp from '#lib/features/agents/ConnectApp.svelte';
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed, can, feature } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';

  const t = messages('agents.connectPage', { title: 'Connect an app', owner: 'Only an owner can connect an app.' });
</script>

<PageHeader title={t('title')} />
<Page>
  {#if !can('viewer')}<Forbidden />
  {:else if feature('agents') && !allowed('connectAgent')}<Notice>{t('owner')}</Notice>
  {:else}<FeatureGate name="agents" icon="bot"><ConnectApp /></FeatureGate>{/if}
</Page>
