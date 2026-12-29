<script lang="ts" module>
  export type Failure = { name: string; error: string };
  export const failuresOf = (results: readonly Failure[]) => results.filter(({ error }) => error);
</script>

<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import Notice from '#lib/ui/Notice.svelte';

  const t = messages('sites.failures', { title: 'One entry failed|{count} entries failed' });
  let { failures }: { failures: readonly Failure[] } = $props();
</script>

{#if failures.length}
  <Notice type="error">
    <p class="font-medium">{t('title', { count: failures.length })}</p>
    <ul class="max-h-40 overflow-y-auto text-[13px]">
      {#each failures as failure, i (i)}<li class="break-all">{failure.name}: {failure.error}</li>{/each}
    </ul>
  </Notice>
{/if}
