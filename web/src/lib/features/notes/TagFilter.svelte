<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';

  const t = messages('notes.filter', { label: 'Filter by tag', all: 'All tags' });
  let { tags, value = $bindable() }: { tags: string[]; value: string } = $props();
</script>

<select class="select w-auto max-w-48" aria-label={t('label')} bind:value>
  <option value="">{t('all')}</option>
  {#each tags as tag (tag)}<option value={tag}>{tag}</option>{/each}
</select>
