<script lang="ts">
  import { maskEmails } from '#lib/mask.ts';
  import { createInfiniteQuery, createQuery, keepPreviousData } from '@tanstack/svelte-query';
  import { page } from '$app/state';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { countryName, isCountry } from '#lib/features/firewall/countries.ts';
  import Flag from '#lib/features/firewall/Flag.svelte';
  import { sitesOptions } from '#lib/features/sites/queries.ts';
  import { dateTime } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import SearchField from '#lib/ui/SearchField.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { afterTyping } from '#lib/ui/typed.svelte.ts';
  import { readable } from './action.ts';
  import { tip } from '#lib/ui/tip.ts';

  type Entry = Schemas['AuditEntry'];
  const t = messages('audit', {
    label: 'Audit log', search: 'Person, action, object or IP', site: 'Site', allSites: 'All sites', when: 'When', who: 'Who', action: 'Action', target: 'Object', ip: 'IP address', result: 'Result', done: 'Done', refused: 'Failed',
    details: 'Details of {action}', none: 'No entries yet', noMatch: 'Nothing matches the filter', more: 'Load older entries', id: 'Entry', close: 'Close', data: 'Data', operation: 'Operation', clear: 'Clear the filter',
  });
  const actor = messages('audit.actors', { user: 'Person', token: 'API token', agent: 'AI agent', system: 'System' });
  /** The overview links to the sign-ins. */
  const asked = page.url.searchParams.get('q') ?? '';
  let input = $state(asked);
  let q = $state(asked);
  let site = $state(0);
  let open = $state.raw<Entry>();

  afterTyping(() => input, (text) => (q = text), 250);
  const sites = createQuery(() => sitesOptions());
  const query = createInfiniteQuery(() => ({
    queryKey: keys.audit({ q, site }), staleTime: 0, placeholderData: keepPreviousData,
    queryFn: ({ pageParam, signal }) => ok(api.GET('/audit', { params: { query: { ...(q && { q }), ...(site && { site_id: site }), ...(pageParam && { before: pageParam }) } }, signal })),
    initialPageParam: 0,
    // Like the jobs: an empty page ends the list.
    getNextPageParam: (last: Entry[]) => last.at(-1)?.id,
  }));
  const entries = $derived(query.data?.pages.flat());
  const columns: Column<Entry>[] = [
    { key: 'action', label: t('action'), value: (e) => readable(e.action), cell: action, sortable: false },
    { key: 'target', label: t('target'), value: (e) => e.target, cell: target, sortable: false, from: 'sm' },
    { key: 'who', label: t('who'), value: (e) => e.actor, cell: who, sortable: false, from: 'md' },
    { key: 'ip', label: t('ip'), value: (e) => e.ip, cell: ip, sortable: false, from: 'lg' },
    { key: 'result', label: t('result'), value: (e) => e.ok, cell: result, sortable: false },
    { key: 'when', label: t('when'), value: (e) => e.at, cell: when, sortable: false },
  ];
  const facts = (e: Entry): [string, string][] => [[t('when'), dateTime(e.at)], [t('who'), `${e.actor} (${actor(e.actor_type as 'user') ?? e.actor_type})`], [t('operation'), e.action], [t('target'), e.target], [t('ip'), e.ip], [t('id'), String(e.id)]];
  function clear() {
    input = q = '';
    site = 0;
  }
</script>

{#snippet when(entry: Entry)}<Time at={entry.at} />{/snippet}
{#snippet flag({ country }: Entry)}{#if country}<Flag code={country} />{' '}{/if}{/snippet}
{#snippet action(entry: Entry)}
  <button type="button" class="link min-h-6 text-start font-medium" {...tip(t('details', { action: readable(entry.action) }))} onclick={() => (open = entry)}>{readable(entry.action)}</button>
  <span class="block text-xs break-all text-muted md:hidden">{@render flag(entry)}{entry.actor}</span>
{/snippet}
{#snippet target(entry: Entry)}<span class="break-all">{entry.target}</span>{/snippet}
{#snippet who(entry: Entry)}<span class="lg:hidden">{@render flag(entry)}</span><span class="break-all">{entry.actor}</span>{#if entry.actor_type !== 'user'}{' '}<span class="badge">{actor(entry.actor_type as 'user') ?? entry.actor_type}</span>{/if}{/snippet}
{#snippet ip(entry: Entry)}{@render flag(entry)}<span class="font-mono text-xs">{entry.ip}</span>{/snippet}
{#snippet result(entry: Entry)}<State state={entry.ok ? 'done' : 'failed'} label={entry.ok ? t('done') : t('refused')} />{/snippet}

<div class="flex flex-wrap items-center gap-2">
  <SearchField class="flex-1 basis-56 sm:max-w-80" label={t('search')} maxlength={100} bind:value={input} />
  <select class="select input-sm w-44" aria-label={t('site')} bind:value={site}>
    <option value={0}>{t('allSites')}</option>
    {#each sites.data ?? [] as { id, name } (id)}<option value={id}>{name}</option>{/each}
  </select>
</div>
{#if entries}
  <Table folds={false} label={t('label')} rows={entries} {columns} key={(e) => e.id}>
    {#snippet empty()}
      <EmptyState icon="clipboard-list" title={q || site ? t('noMatch') : t('none')}>{#if q || site}<button type="button" class="btn" onclick={clear}>{t('clear')}</button>{/if}</EmptyState>
    {/snippet}
  </Table>
  {#if query.hasNextPage}<div><button type="button" class="btn" disabled={query.isFetchingNextPage} onclick={() => query.fetchNextPage()}>{t('more')}</button></div>{/if}
{:else if query.isError}
  <ErrorState error={query.error} retry={() => query.refetch()} />
{:else}
  <Skeleton rows={10} />
{/if}

{#if open}
  <Dialog title={readable(open.action)} onclose={() => (open = undefined)}>
    <dl class="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-[13px]">
      {#each facts(open).filter(([, value]) => value) as [term, value] (term)}<dt class="text-muted">{term}</dt><dd class="break-all">{value}{#if term === t('ip') && isCountry(open.country ?? '')}<span class="ms-2 inline-block"><Flag code={open.country!} named /> {countryName(open.country!)}</span>{/if}</dd>{/each}
    </dl>
    {#if Object.keys(open.detail).length}
      <h3 class="mt-4 mb-1 text-[13px] font-semibold">{t('data')}</h3>
      <pre class="max-h-72 overflow-auto rounded-md border border-border bg-surface-2 p-3 text-xs break-all whitespace-pre-wrap">{maskEmails(JSON.stringify(open.detail, null, 2))}</pre>
    {/if}
    {#snippet footer()}<button type="button" class="btn" onclick={() => (open = undefined)}>{t('close')}</button>{/snippet}
  </Dialog>
{/if}
