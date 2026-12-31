<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { codingOptions, waiting } from '#lib/features/coding/queries.ts';
  import { messages } from '#lib/i18n/index.ts';

  const t = messages('shell.agents', { waiting: '1 agent waits for you|{count} agents wait for you' });
  /** Also for the entry around it, which then leads to what waits. */
  let { count = $bindable(0) }: { count?: number } = $props();
  const query = createQuery(() => ({ ...codingOptions(), refetchInterval: 60_000 }));
  const waits = $derived(waiting(query.data?.workspaces ?? []).length);
  $effect(() => {
    count = waits;
    return () => (count = 0);
  });
</script>

{#if waits}<span class="ms-auto min-w-4 rounded-sm bg-accent-fill px-1 text-center text-[10px] leading-4 font-semibold text-accent-fg"><span aria-hidden="true">{waits}</span><span class="sr-only">{t('waiting', { count: waits })}</span></span>{/if}
