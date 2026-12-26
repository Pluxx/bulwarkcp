<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import { historyOf, type Kind } from './history.ts';

  const t = messages('history.link', { history: 'History' });
  let { kind }: { kind: Kind } = $props();
</script>

{#if allowed('listRevisions')}<a class="btn btn-sm" href={historyOf(kind)}><Icon name="history" />{t('history')}</a>{/if}
