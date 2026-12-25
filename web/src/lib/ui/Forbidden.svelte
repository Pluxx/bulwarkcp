<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import EmptyState from './EmptyState.svelte';

  const t = messages('ui.forbidden', { title: 'You have no access to this page', text: 'Ask an admin of this server if you need it.' });
  /** For a page the role of the signed-in user may not open. */
  let { text = t('text') }: { text?: string } = $props();
</script>

<div class="card"><EmptyState icon="lock" title={t('title')} {text} /></div>
