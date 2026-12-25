<script lang="ts">
  import { page } from '$app/state';
  import { messages } from '#lib/i18n/index.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';

  const t = messages('error.page', { missing: 'This page does not exist', missingText: 'The address may be old, or the object was deleted.', broken: 'This page could not be opened', brokenText: 'The panel may have been updated. Reload the page.', home: 'Go to the overview', reload: 'Reload' });
  const missing = $derived(page.status === 404);
</script>

<svelte:head><title>{missing ? t('missing') : t('broken')}</title></svelte:head>
<main class="grid min-h-dvh place-content-center">
  <EmptyState heading="h1" icon={missing ? 'search' : 'circle-alert'} title={missing ? t('missing') : t('broken')} text={missing ? t('missingText') : t('brokenText')}>
    {#if missing}<a class="btn" href="/">{t('home')}</a>{:else}<button type="button" class="btn" onclick={() => location.reload()}>{t('reload')}</button>{/if}
  </EmptyState>
</main>
