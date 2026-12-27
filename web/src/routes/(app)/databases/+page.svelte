<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { limitReached } from '#lib/features/customer/limits.ts';
  import CreateDatabase from '#lib/features/databases/CreateDatabase.svelte';
  import Databases from '#lib/features/databases/Databases.svelte';
  import { databasesOptions, type Engine } from '#lib/features/databases/queries.ts';
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed, feature } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';

  const t = messages('databases', { title: 'Databases', create: 'Create database' });
  const query = createQuery(() => ({ ...databasesOptions(), enabled: feature('databases') }));
  const reached = $derived(limitReached('databases'));
  let engine = $state<Engine>();
  let creating = $state(false);
</script>

<PageHeader title={t('title')} count={feature('databases') ? query.data?.length : undefined}>
  {#snippet actions()}
    {#if allowed('createDatabase') && reached}<p class="text-xs text-muted sm:max-w-sm">{reached}</p>{:else if allowed('createDatabase')}<button type="button" class="btn btn-sm btn-primary" onclick={() => (creating = true)}><Icon name="plus" />{t('create')}</button>{/if}
  {/snippet}
</PageHeader>
<Page><FeatureGate name="databases" icon="database"><Databases bind:engine oncreate={() => (creating = true)} /></FeatureGate></Page>
{#if creating}<CreateDatabase {engine} oncreated={(created) => (engine = created)} onclose={() => (creating = false)} />{/if}
