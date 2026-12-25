<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import type { Count } from './logcheck.ts';

  const t = messages('logcheck.site', { gone: 'Deleted site' });
  let { count }: { count: Count } = $props();
</script>

{#if count.site}<a class="link" href="/sites/{count.site_id}/logs">{count.site}</a>{:else}{t('gone')}{/if}
