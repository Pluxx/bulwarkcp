<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import SubTabs from '#lib/ui/SubTabs.svelte';
  import SiteLogs from './SiteLogs.svelte';

  const t = messages('sites.logPage', { parts: 'Logs and errors', lines: 'Logs', errors: 'Error overview' });
</script>

<SubTabs label={t('parts')} items={[{ id: 'lines', label: t('lines') }, { id: 'errors', label: t('errors') }]}>
  {#snippet children(tab)}
    {#if tab === 'lines'}<SiteLogs />
    {:else}{#await import('./SiteErrors.svelte')}<Skeleton class="h-48" />{:then { default: SiteErrors }}<SiteErrors />{/await}{/if}
  {/snippet}
</SubTabs>
