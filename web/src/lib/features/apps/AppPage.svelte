<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { onEvent } from '#lib/events/index.svelte.ts';
  import { openSite } from '#lib/features/sites/site.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import SubTabs from '#lib/ui/SubTabs.svelte';
  import { appOptions } from './app.ts';
  import AppOverview from './AppOverview.svelte';

  const t = messages('apps.page', { parts: 'Parts of the app', overview: 'Overview', logs: 'Logs', settings: 'Settings', none: 'No app here', noneText: 'This site runs without containers.' });
  const site = $derived(openSite()());
  const query = createQuery(() => ({ ...appOptions(site.id), enabled: Boolean(site.container_app) }));
  const tabs = $derived((['overview', 'logs', 'settings'] as const).filter((id) => id !== 'settings' || allowed('updateApp')));

  // A new release shows up as soon as its job starts; the end of a job refreshes the whole site.
  $effect(() =>
    onEvent('job', ({ data, site_id }) => {
      if ((data.site_id ?? site_id) === site.id && data.state === 'running') void queryClient.invalidateQueries({ queryKey: appOptions(site.id).queryKey });
    }),
  );
</script>

{#if !site.container_app}
  <div class="card"><EmptyState icon="container" title={t('none')} text={t('noneText')} /></div>
{:else}
  <SubTabs label={t('parts')} items={tabs.map((id) => ({ id, label: t(id) }))}>
    {#snippet children(tab)}
      <Load {query} rows={8}>
        {#snippet children(details)}
          {#if tab === 'overview'}<AppOverview {details} />
          {:else if tab === 'logs'}{#await import('./AppLogs.svelte')}<Skeleton class="h-96" />{:then { default: AppLogs }}<AppLogs {details} />{/await}
          {:else}{#await import('./AppSettings.svelte')}<Skeleton class="h-96" />{:then { default: AppSettings }}<AppSettings {details} />{/await}{/if}
        {/snippet}
      </Load>
    {/snippet}
  </SubTabs>
{/if}
