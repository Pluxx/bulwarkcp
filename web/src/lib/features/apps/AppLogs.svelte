<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import LogSearch from '#lib/features/docker/LogSearch.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { hasDatabase, type AppDetails } from './app.ts';

  const t = messages('apps.logs', { which: 'Which log', app: 'App', database: 'Database' });
  let { details }: { details: AppDetails } = $props();
  const { site_id, name } = $derived(details.app);
  const services = $derived((['app', 'database'] as const).filter((service) => service === 'app' || hasDatabase(details)));
  let service = $state<'app' | 'database'>('app');
</script>

<LogSearch name={service === 'app' ? name : `${name}, ${t('database')}`} queryKey={keys.siteLooks(site_id, 'app-log', service)} load={(lines, search, signal) => ok(api.GET('/sites/{site_id}/container-app/logs', { params: { path: { site_id }, query: { service, lines, ...(search && { search }) } }, signal }))}>
  {#if services.length > 1}
    <div class="segmented" role="group" aria-label={t('which')}>
      {#each services as one (one)}<button type="button" aria-pressed={service === one} onclick={() => (service = one)}>{t(one)}</button>{/each}
    </div>
  {/if}
</LogSearch>
