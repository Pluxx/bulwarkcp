<script lang="ts">
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { can, feature } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import type { LayoutProps } from './$types';

  const t = messages('docker', { title: 'Docker' });
  let { children }: LayoutProps = $props();
</script>

{#if can('admin') && feature('docker')}
  {@render children()}
{:else}
  <PageHeader title={t('title')} />
  <Page>{#if can('admin')}<FeatureGate name="docker" icon="container" />{:else}<Forbidden />{/if}</Page>
{/if}
