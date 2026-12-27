<script lang="ts">
  import { createQuery, keepPreviousData } from '@tanstack/svelte-query';
  import { MediaQuery } from 'svelte/reactivity';
  import { api, ok } from '#lib/api/client.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import LogView from '#lib/ui/LogView.svelte';
  import SearchField from '#lib/ui/SearchField.svelte';
  import { afterTyping } from '#lib/ui/typed.svelte.ts';
  import type { Stack } from './stack.ts';

  const t = messages('docker.logs', { log: 'Log of {name}', lines: 'Last {count} lines', amount: 'Number of lines', refresh: 'Load again', search: 'Search the log', none: 'No line of the log contains “{text}”' });
  let { stack }: { stack: Stack } = $props();
  /** Chat of players can be long. Only a short log breaks its lines, because then all of them are drawn. */
  const narrow = new MediaQuery('width < 40rem');
  const WRAP_TO = 500;
  let lines = $state(200);
  let input = $state('');
  let q = $state('');
  afterTyping(() => input, (text) => (q = text), 300);
  const query = createQuery(() => ({ queryKey: [...keys.stacks.logs(stack.id), lines, q], placeholderData: keepPreviousData, queryFn: ({ signal }) => ok(api.GET('/stacks/{id}/logs', { params: { path: { id: stack.id }, query: { lines, ...(q && { q }) } }, signal })), staleTime: 0, gcTime: 0 }));
</script>

<div class="flex flex-wrap items-center gap-2">
  <SearchField class="w-full sm:max-w-72" label={t('search')} maxlength={200} bind:value={input} />
  <select class="select input-sm w-44" aria-label={t('amount')} bind:value={lines}>{#each [200, 1000, 2000] as count (count)}<option value={count}>{t('lines', { count })}</option>{/each}</select>
  <button type="button" class="btn btn-sm" disabled={query.isFetching} onclick={() => query.refetch()}><Icon name="refresh" class={query.isFetching ? 'spin' : ''} />{t('refresh')}</button>
</div>
<Load {query}>{#snippet children(log)}<LogView label={t('log', { name: stack.name })} lines={log.lines} filter={false} wrap={narrow.current && log.lines.length <= WRAP_TO} empty={q ? t('none', { text: q }) : undefined} class="h-[60dvh]" />{/snippet}</Load>
