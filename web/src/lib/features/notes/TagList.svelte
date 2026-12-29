<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';

  const t = messages('notes.tags', { label: 'Tags' });
  let { tags }: { tags?: string[] } = $props();
</script>

{#if tags?.length}
  <ul class="flex flex-wrap gap-1" aria-label={t('label')}>
    {#each tags as tag (tag)}<li class="rounded-sm border border-border bg-surface-2 px-1.5 text-xs break-all text-muted">{tag}</li>{/each}
  </ul>
{/if}
