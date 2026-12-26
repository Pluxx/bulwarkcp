<script lang="ts">
  import { createQuery, keepPreviousData } from '@tanstack/svelte-query';
  import { MediaQuery } from 'svelte/reactivity';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { api, ok } from '#lib/api/client.ts';
  import ExplainButton from '#lib/features/assistant/ExplainButton.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import { lastErrors } from '#lib/ui/log.ts';
  import LogView from '#lib/ui/LogView.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { SOURCES, servicesWithLog } from './journal.ts';
  import { systemOptions } from './queries.ts';

  const t = messages('system.log', {
    label: 'System log', source: 'Source', all: 'Everything', signin: 'Sign-ins', kernel: 'Kernel', panel: 'BulwarkCP', priority: 'Priority', any: 'All messages', warning: 'Warnings and errors', err: 'Errors only',
    lines: 'Lines', count: '{count} lines', search: 'Search for', submit: 'Search', refresh: 'Refresh', truncated: 'Older lines are not shown. Choose a source or search for a word to go further back.',
  });
  type Priority = 'any' | 'warning' | 'err';
  const params = $derived(page.url.searchParams);
  const source = $derived(params.get('source') ?? 'all');
  const priority = $derived<Priority>((['warning', 'err'] as const).find((one) => one === params.get('priority')) ?? 'any');
  const q = $derived(params.get('q') ?? '');
  let lines = $state(200);
  const system = createQuery(systemOptions);
  const services = $derived(servicesWithLog(system.data?.services ?? []));
  // One from a link stays in the list, also before the services are known.
  const sources = $derived([...SOURCES.map((value) => ({ value: value as string, label: t(value) })), ...[...new Set([...services, ...(SOURCES.some((one) => one === source) ? [] : [source])])].map((value) => ({ value, label: value }))]);
  const filter = $derived({ source, lines, ...(priority !== 'any' && { priority }), ...(q && { q }) });
  const query = createQuery(() => ({
    queryKey: keys.systemLog(filter), queryFn: ({ signal }) => ok(api.GET('/system/logs', { params: { query: filter }, signal }), { foreign: true }),
    staleTime: 0, gcTime: 0, refetchOnWindowFocus: false, placeholderData: keepPreviousData,
  }));
  const phone = new MediaQuery('width < 40rem');

  // svelte-ignore state_referenced_locally
  let typed = $state(q);
  $effect.pre(() => void (typed = q));
  function show(change: Record<string, string>) {
    const next = new URLSearchParams(page.url.search);
    for (const [name, value] of Object.entries(change)) if (value && value !== 'any' && value !== 'all') next.set(name, value); else next.delete(name);
    void goto(`/system/log${next.size ? `?${next}` : ''}`, { replace: true, reset: false });
  }
  function search(event: SubmitEvent) {
    event.preventDefault();
    if (typed.trim() === q) void query.refetch();
    else show({ q: typed.trim() });
  }
</script>

<form class="grid grid-cols-2 items-end gap-3 lg:grid-cols-[11rem_12rem_9rem_minmax(12rem,1fr)_auto_auto]" role="search" onsubmit={search}>
  <Select label={t('source')} value={source} options={sources} onchange={({ currentTarget }) => show({ source: currentTarget.value })} />
  <Select label={t('priority')} value={priority} options={(['any', 'warning', 'err'] as const).map((value) => ({ value, label: t(value) }))} onchange={({ currentTarget }) => show({ priority: currentTarget.value })} />
  <Select label={t('lines')} bind:value={lines} options={[100, 200, 500, 1000].map((count) => ({ value: count, label: t('count', { count }) }))} />
  <TextField label={t('search')} type="search" bind:value={typed} maxlength={200} autocomplete="off" autocapitalize="off" spellcheck={false} />
  <button type="submit" class="btn"><Icon name="search" />{t('submit')}</button>
  <button type="button" class="btn" aria-busy={query.isFetching} onclick={() => query.refetch()}><Icon name={query.isFetching ? 'loader' : 'refresh'} class={query.isFetching ? 'spin' : ''} />{t('refresh')}</button>
</form>
{#if query.isError}<div class="card"><ErrorState error={query.error} retry={() => query.refetch()} /></div>
{:else if query.data}
  {#if query.data.truncated}<Notice>{t('truncated')}</Notice>{/if}
  <LogView label={t('label')} lines={query.data.lines} live={false} filter={false} wrap={phone.current} class="h-[62dvh] min-h-64 min-w-0">
    {#snippet actions(shown)}{#if shown.length}<ExplainButton kind="log" subject={t('label')} text={() => getSelection()?.toString().trim() || lastErrors(shown)} />{/if}{/snippet}
  </LogView>
{:else}<Skeleton class="h-96" />{/if}
