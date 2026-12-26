<script lang="ts">
  import { createInfiniteQuery, createQuery, keepPreviousData } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { readable } from '#lib/features/audit/action.ts';
  import { dateTime } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { agentsOptions } from './queries.ts';

  type ToolCall = Schemas['ToolCall'];
  const t = messages('agents.calls', { label: 'Tool calls', agent: 'Agent', all: 'All agents', tool: 'Tool', outcome: 'Result', when: 'When', input: 'Input', session: 'Session', none: 'No calls yet', noneText: 'Everything an agent does is listed here.', more: 'Load older calls', close: 'Close', noInput: 'Without input' });
  const outcomes = messages('agents.outcomes', { ok: 'Done', denied: 'Not allowed', needs_approval: 'Asked', error: 'Failed' });
  const outcomeName = (value: string) => outcomes(value as 'ok') ?? value;
  const LOOK: Record<string, string> = { denied: 'rejected', needs_approval: 'pending' };
  let agent = $state(0);
  let open = $state.raw<ToolCall>();
  const agents = createQuery(agentsOptions);
  const query = createInfiniteQuery(() => ({
    queryKey: keys.agents.calls({ agent }), staleTime: 0, placeholderData: keepPreviousData,
    queryFn: ({ pageParam, signal }) => ok(api.GET('/agents/calls', { params: { query: { ...(agent && { agent_id: agent }), ...(pageParam && { before: pageParam }) } }, signal })),
    initialPageParam: 0,
    getNextPageParam: (last: ToolCall[]) => last.at(-1)?.id,
  }));
  const calls = $derived(query.data?.pages.flat());
  const pretty = (input: string) => {
    try {
      return JSON.stringify(JSON.parse(input), null, 2);
    } catch {
      return input;
    }
  };
  const columns: Column<ToolCall>[] = [
    { key: 'tool', label: t('tool'), value: (c) => c.tool, cell: tool, sortable: false },
    { key: 'agent', label: t('agent'), value: (c) => c.agent, sortable: false, from: 'sm' },
    { key: 'input', label: t('input'), value: (c) => c.input, cell: input, sortable: false, from: 'lg' },
    { key: 'outcome', label: t('outcome'), value: (c) => c.outcome, cell: outcome, sortable: false },
    { key: 'when', label: t('when'), value: (c) => c.at, cell: when, sortable: false },
  ];
</script>

{#snippet tool(call: ToolCall)}<button type="button" class="link min-h-6 text-start font-medium" onclick={() => (open = call)}>{readable(call.tool)}</button>{/snippet}
{#snippet input(call: ToolCall)}<span class="block max-w-[36vw] truncate font-mono text-xs">{call.input}</span>{/snippet}
{#snippet outcome(call: ToolCall)}<State state={LOOK[call.outcome] ?? call.outcome} label={outcomeName(call.outcome)} />{/snippet}
{#snippet when(call: ToolCall)}<Time at={call.at} />{/snippet}

<select class="select input-sm w-52 max-w-full" aria-label={t('agent')} bind:value={agent}>
  <option value={0}>{t('all')}</option>
  {#each agents.data ?? [] as { id, name } (id)}<option value={id}>{name}</option>{/each}
</select>
{#if calls}
  <Table folds={false} label={t('label')} rows={calls} {columns} key={(c) => c.id}>
    {#snippet empty()}<EmptyState icon="list-checks" title={t('none')} text={t('noneText')} />{/snippet}
  </Table>
  {#if query.hasNextPage}<div><button type="button" class="btn" disabled={query.isFetchingNextPage} onclick={() => query.fetchNextPage()}>{t('more')}</button></div>{/if}
{:else if query.isError}<ErrorState error={query.error} retry={() => query.refetch()} />{:else}<Skeleton rows={8} />{/if}

{#if open}
  <Dialog title={readable(open.tool)} onclose={() => (open = undefined)}>
    <dl class="mb-3 grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-[13px]">
      {#each [[t('agent'), open.agent], [t('when'), dateTime(open.at)], [t('outcome'), outcomeName(open.outcome)], [t('session'), open.session]] as [term, value] (term)}<dt class="text-muted">{term}</dt><dd class="break-all">{value || '–'}</dd>{/each}
    </dl>
    <h3 class="label">{t('input')}</h3>
    <pre class="max-h-72 overflow-auto rounded-md border border-border bg-surface-2 p-3 text-xs break-all whitespace-pre-wrap">{pretty(open.input) || t('noInput')}</pre>
    {#snippet footer()}<button type="button" class="btn" onclick={() => (open = undefined)}>{t('close')}</button>{/snippet}
  </Dialog>
{/if}
