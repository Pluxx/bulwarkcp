<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { SvelteSet } from 'svelte/reactivity';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { duration, metric, number, period } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Select from '#lib/ui/Select.svelte';
  import State from '#lib/ui/State.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { ENGINES, type Engine } from './queries.ts';
  import { isLong, MINUTES, secondsLeft, SLOWER, slowerThan, type SlowQuery } from './slow.ts';

  const t = messages('databases.slow', {
    title: 'Slow queries', table: 'Recorded queries', about: 'While it records, {engine} does a little more work; the recording ends on its own. Queries are shown without their values.', minutes: 'Record for', slower: 'Slower than', other: 'Other…', own: 'Milliseconds', range: 'Enter a whole number from 10 to 60,000.', start: 'Start recording',
    recording: 'Recording', left: '{time} left', ending: 'ends now', stop: 'Stop recording', refresh: 'Refresh', last: 'Last recording:', never: 'Nothing has been recorded yet.', noneYet: 'No slow query so far.', none: 'The last recording found no slow query.',
    query: 'Query', database: 'Database', count: 'Count', total: 'Total', longest: 'Longest', more: 'Show all', less: 'Show less', filter: 'Filter queries',
    openConnections: 'Connections that are already open are not recorded.', allRuns: 'Count and total include the fast runs of these queries.', restartTitle: 'Restart PostgreSQL?', restartText: 'PostgreSQL has to restart to record. Sites lose their connection to it for a few seconds. Later recordings need no restart until PostgreSQL is restarted for another reason.', restartAction: 'Restart and record',
  });
  let { engine }: { engine: Engine } = $props();
  const key = $derived(keys.databases.slow(engine));
  const query = createQuery(() => ({ queryKey: key, queryFn: () => ok(api.GET('/databases/slow', { params: { query: { engine } } })), staleTime: 0 }));
  const refresh = () => queryClient.invalidateQueries({ queryKey: key });
  const until = $derived(query.data?.until ?? 0);

  let now = $state(Date.now());
  const left = $derived(secondsLeft(until, now));
  // The clock only runs while a recording does, and asks the server once when it is over.
  $effect(() => {
    if (!until) return;
    now = Date.now();
    const clock = setInterval(() => (now = Date.now()), 1000);
    const end = setTimeout(refresh, secondsLeft(until, Date.now()) * 1000 + 2000);
    return () => { clearInterval(clock); clearTimeout(end); };
  });

  const OWN = 0;
  let minutes = $state<number>(MINUTES[0]);
  let slower = $state<number>(SLOWER[1]);
  let own = $state('');
  const form = new Form(async () => {
    const slower_ms = slower === OWN ? slowerThan(own) : slower;
    if (!form.check({ slower_ms: !slower_ms && t('range') })) return;
    const restart = query.data?.needs_restart ?? false;
    if (restart && !(await confirmAction({ title: t('restartTitle'), body: t('restartText'), action: t('restartAction') }))) return;
    await ok(api.PUT('/databases/slow', { body: { engine, minutes, slower_ms: slower_ms!, restart } }));
    await refresh();
  }, ['slower_ms']);
  let stopping = $state(false);
  async function stop() {
    stopping = true;
    await attempt(async () => {
      await ok(api.PUT('/databases/slow', { body: { engine, minutes: 0, slower_ms: SLOWER[1] } }));
      await refresh();
    });
    stopping = false;
  }

  const time = (ms: number) => (ms >= 60_000 ? duration(ms / 1000) : ms >= 1000 ? metric(ms / 1000, 'seconds') : metric(ms, 'milliseconds'));
  const rowKey = ({ database, query }: SlowQuery) => `${database} ${query}`;
  const opened = new SvelteSet<string>();
  const toggle = (id: string) => void (opened.delete(id) || opened.add(id));
  const columns: Column<SlowQuery>[] = [
    { key: 'query', label: t('query'), value: (row) => row.query, cell: text, sortable: false },
    { key: 'database', label: t('database'), value: (row) => row.database, from: 'md' },
    { key: 'count', label: t('count'), value: (row) => row.count, cell: count, num: true, from: 'sm' },
    { key: 'total', label: t('total'), value: (row) => row.total_ms, cell: total, num: true },
    { key: 'longest', label: t('longest'), value: (row) => row.max_ms, cell: longest, num: true, from: 'sm' },
  ];
</script>

{#snippet text(row: SlowQuery)}
  {const id = $derived(rowKey(row))}
  {const open = $derived(opened.has(id))}
  <code class="font-mono text-xs [overflow-wrap:anywhere] {open || !isLong(row.query) ? 'block whitespace-pre-wrap' : 'line-clamp-2'}">{row.query}</code>
  {#if isLong(row.query)}<button type="button" class="link mt-0.5 min-h-6 text-xs" aria-expanded={open} onclick={() => toggle(id)}>{t(open ? 'less' : 'more')}</button>{/if}
{/snippet}
{#snippet count(row: SlowQuery)}{number(row.count)}{/snippet}
{#snippet total(row: SlowQuery)}{time(row.total_ms)}{/snippet}
{#snippet longest(row: SlowQuery)}{time(row.max_ms)}{/snippet}

<Section title={t('title')} text={`${t('about', { engine: ENGINES[engine] })} ${t(engine === 'mariadb' ? 'openConnections' : 'allRuns')}`}>
  <Load {query} rows={3}>
    {#snippet children({ queries, started })}
      <div class="grid gap-4 px-4 pb-4">
        {#if until}
          <div class="flex flex-wrap items-center gap-x-4 gap-y-2 text-[13px]">
            <State state="running" label={t('recording')} />
            <p class="tabular-nums">{left ? t('left', { time: duration(left) }) : t('ending')}</p>
            <div class="flex flex-wrap gap-2 sm:ms-auto">
              <button type="button" class="btn btn-sm" disabled={query.isFetching} onclick={refresh}><Icon name="refresh" class={query.isFetching ? 'spin' : ''} />{t('refresh')}</button>
              {#if allowed('setSlowQueries')}<button type="button" class="btn btn-sm" disabled={stopping} onclick={stop}><Icon name="square" />{t('stop')}</button>{/if}
            </div>
          </div>
        {:else if allowed('setSlowQueries')}
          <form class="grid gap-3" novalidate onsubmit={form.submit}>
            {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
            <div class="flex flex-wrap items-start gap-3">
              <Select class="w-36" label={t('minutes')} bind:value={minutes} options={MINUTES.map((value) => ({ value, label: period(value * 60) }))} />
              <Select class="w-36" label={t('slower')} bind:value={slower} options={[...SLOWER.map((value) => ({ value: value as number, label: time(value) })), { value: OWN, label: t('other') }]} />
              {#if slower === OWN}<TextField class="w-44" label={t('own')} type="number" min="10" max="60000" step="1" inputmode="numeric" required bind:value={own} error={form.field('slower_ms')} />{/if}
              <div class="pt-[1.55rem]"><SubmitButton label={t('start')} busy={form.busy} /></div>
            </div>
          </form>
        {/if}
        {#if !started}<p class="text-[13px] text-muted">{t('never')}</p>
        {:else}
          {#if !until}<p class="text-xs text-muted">{t('last')} <Time at={started} /></p>{/if}
          {#if queries.length}<Table label={t('table')} rows={queries} {columns} key={rowKey} nameOf={({ query }) => query.slice(0, 40)} sort={{ key: 'total', down: true }} filter={queries.length > 8 ? t('filter') : undefined} step={20} />
          {:else}<p class="text-[13px]">{t(until ? 'noneYet' : 'none')}</p>{/if}
        {/if}
      </div>
    {/snippet}
  </Load>
</Section>
