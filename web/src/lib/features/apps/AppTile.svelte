<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import Tile from '#lib/features/sites/Tile.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import State from '#lib/ui/State.svelte';
  import { appOptions, stateOf } from './app.ts';

  const t = messages('apps.tile', { app: 'App', version: 'Version {version}.', open: 'Open the app' });
  /** The app of a site, on the overview of the site. */
  let { siteId }: { siteId: number } = $props();
  const query = createQuery(() => appOptions(siteId));
</script>

<Tile icon="container" label={t('app')} loading={query.isLoading} failed={query.isError} bad={query.data?.app.state === 'failed'}>
  {#if query.data}<State {...stateOf(query.data.app.state)} />{/if}
  {#snippet note()}{#if query.data?.app.version}<span class="break-all">{t('version', { version: query.data.app.version })}</span>{' '}{/if}<a class="link" href="/sites/{siteId}/app">{t('open')}</a>{/snippet}
</Tile>
