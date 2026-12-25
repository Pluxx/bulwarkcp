<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import LogView from '#lib/ui/LogView.svelte';
  import type { Stack } from './stack.ts';

  const t = messages('docker.logs', { log: 'Log of {name}', lines: 'Last {count} lines', amount: 'Number of lines', refresh: 'Load again' });
  let { stack }: { stack: Stack } = $props();
  let lines = $state(200);
  const query = createQuery(() => ({ queryKey: [...keys.stacks.logs(stack.id), lines], queryFn: () => ok(api.GET('/stacks/{id}/logs', { params: { path: { id: stack.id }, query: { lines } } })), staleTime: 0, gcTime: 0 }));
</script>

<div class="flex items-center gap-2">
  <select class="select input-sm w-44" aria-label={t('amount')} bind:value={lines}>{#each [200, 1000, 2000] as count (count)}<option value={count}>{t('lines', { count })}</option>{/each}</select>
  <button type="button" class="btn btn-sm" disabled={query.isFetching} onclick={() => query.refetch()}><Icon name="refresh" class={query.isFetching ? 'spin' : ''} />{t('refresh')}</button>
</div>
<Load {query}>{#snippet children(log)}<LogView label={t('log', { name: stack.name })} lines={log.lines} class="h-[60dvh]" />{/snippet}</Load>
