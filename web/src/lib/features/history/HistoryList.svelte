<script lang="ts">
  import { createInfiniteQuery, keepPreviousData } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { fieldName } from './fields.ts';
  import { kindName, KINDS, type Filter, type Revision } from './history.ts';
  import RevisionDialog from './RevisionDialog.svelte';
  import { tip } from '#lib/ui/tip.ts';

  const t = messages('history', {
    label: 'History of settings', about: 'Changes of the last 180 days, without passwords and other secrets.', what: 'What', who: 'Who', when: 'When', details: 'Show the change of {name}', created: 'New', deleted: 'Deleted', and: '{names} and one more|{names} and {count} more', undone: 'Undone',
    none: 'No changes yet', noneText: 'When somebody changes these settings, you see here what was different before, and can go back.', more: 'Load older changes',
  });
  let { filter = {}, reset }: { filter?: Filter; /** Shows everything again, for a list that a filter left empty. */ reset?: { label: string; run: () => void } } = $props();
  /** Rows that the server sends at once. */
  const PAGE = 50;
  const query = createInfiniteQuery(() => ({
    queryKey: keys.revisions.list(filter), staleTime: 0, placeholderData: keepPreviousData,
    queryFn: ({ pageParam, signal }) => ok(api.GET('/revisions', { params: { query: { ...(filter.kind && { kind: filter.kind }), ...(filter.site && { site_id: filter.site }), ...(filter.object && { object_id: filter.object }), ...(pageParam && { before: pageParam }) } }, signal })),
    initialPageParam: 0,
    getNextPageParam: (last: Revision[]) => (last.length < PAGE ? undefined : last.at(-1)?.id),
  }));
  const entries = $derived(query.data?.pages.flat());
  let open = $state.raw<Revision>();
  const SHOWN = 3;
  const nameOf = ({ name, kind }: Revision) => name || kindName(kind);
  function fieldsOf({ fields, created, deleted }: Revision): string {
    if (created || deleted) return t(created ? 'created' : 'deleted');
    const names = [...new Set(fields.map((field) => fieldName(field) ?? field))];
    const shown = names.slice(0, SHOWN).join(', ');
    return names.length > SHOWN ? t('and', { names: shown, count: names.length - SHOWN }) : shown;
  }
  const columns: Column<Revision>[] = [
    { key: 'what', label: t('what'), value: nameOf, cell: what, sortable: false },
    { key: 'who', label: t('who'), value: ({ actor }) => actor, cell: who, sortable: false, from: 'md' },
    { key: 'when', label: t('when'), value: ({ at }) => at, cell: when, sortable: false },
  ];
</script>

{#snippet what(entry: Revision)}
  <span class="flex items-start gap-2">
    <Icon name={KINDS[entry.kind]} class="mt-1 text-muted" />
    <span class="min-w-0">
      <button type="button" class="link min-h-6 text-start font-medium [overflow-wrap:anywhere]" {...tip(t('details', { name: nameOf(entry) }))} onclick={() => (open = entry)}>{nameOf(entry)}</button>
      {#if entry.name}<span class="text-xs text-muted">{kindName(entry.kind)}</span>{/if}
      {#if entry.undone}<State state="undone" label={t('undone')} />{/if}
      <span class="block text-xs [overflow-wrap:anywhere]">{fieldsOf(entry)}</span>
      <span class="block text-xs break-all text-muted md:hidden">{entry.actor}</span>
    </span>
  </span>
{/snippet}
{#snippet who(entry: Revision)}<span class="break-all">{entry.actor}</span>{/snippet}
{#snippet when(entry: Revision)}<Time at={entry.at} />{/snippet}

<p class="mb-3 text-[13px] text-muted">{t('about')}</p>
{#if entries}
  <Table folds={false} label={t('label')} rows={entries} {columns} key={({ id }) => id}>
    {#snippet empty()}<EmptyState icon="history" title={t('none')} text={t('noneText')}>{#if reset}<button type="button" class="btn" onclick={reset.run}>{reset.label}</button>{/if}</EmptyState>{/snippet}
  </Table>
  {#if query.hasNextPage}<div class="mt-3"><button type="button" class="btn" disabled={query.isFetchingNextPage} onclick={() => query.fetchNextPage()}>{t('more')}</button></div>{/if}
{:else if query.isError}
  <ErrorState error={query.error} retry={() => query.refetch()} />
{:else}
  <Skeleton rows={8} />
{/if}
{#if open}<RevisionDialog revision={open} onclose={() => (open = undefined)} />{/if}
