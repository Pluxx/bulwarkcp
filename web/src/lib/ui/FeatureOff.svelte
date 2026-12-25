<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import { can } from '#lib/session.svelte.ts';
  import EmptyState from './EmptyState.svelte';

  const t = messages('feature.off', { title: 'This feature is switched off', owner: 'Switch it on to use this page. Until then it uses no memory.', others: 'An owner can switch it on under Settings, Features.', open: 'Open features' });
</script>

<EmptyState icon="toggle" title={t('title')} text={can('owner') ? t('owner') : t('others')}>
  {#if can('owner')}<a class="btn" href="/settings/features">{t('open')}</a>{/if}
</EmptyState>
