<script lang="ts">
  import { createQuery, keepPreviousData } from '@tanstack/svelte-query';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { api, ok } from '#lib/api/client.ts';
  import ExplainButton from '#lib/features/assistant/ExplainButton.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import { lastErrors } from '#lib/ui/log.ts';
  import LogView from '#lib/ui/LogView.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import Switch from '#lib/ui/Switch.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { serverZone } from '#lib/serverZone.svelte.ts';
  import { dateTimeIn, ownZone, sameClock } from '#lib/zones.ts';
  import { isFiltered, logAddress, readFilter, SPANS, STATUSES, toQuery, type LogFilter } from './logFilter.ts';
  import { fromLocalInput, toLocalInput } from './schedule.ts';
  import { hasProcess, openSite } from './site.ts';
  import SiteNotice from './SiteNotice.svelte';

  const t = messages('sites.logs', {
    which: 'Log', access: 'Visits', error: 'Web server errors', php: 'PHP errors', phpWorkers: 'PHP and commands', app: 'App output', workers: 'Permanent commands', cron: 'Cron', lines: 'Lines', count: '{count} lines', refresh: 'Refresh', label: 'Log: {name}', follow: 'Follow', followText: 'New lines appear every {seconds} seconds, except while this tab is hidden.', explain: '“Explain” sends the lines you selected to the assistant, or else the last errors.',
    accessText: 'Every request to this site, with the visitor’s IP address.', errorText: 'What the web server could not do, e.g. missing files or an app that did not answer.', phpText: 'Errors and other output of PHP.', phpWorkersText: 'Errors and other output of PHP and of the permanent commands.', workersText: 'What the permanent commands print.', appText: 'What your app writes while it runs.', cronText: 'What your scheduled commands print.',
    search: 'Search for', searchHelp: 'A path, a word or an address as the log shows it', status: 'Status', anyStatus: 'All', s2xx: '2xx: answered', s3xx: '3xx: sent on', s4xx: '4xx: refused or not found', s5xx: '5xx: failed', span: 'Time', anyTime: 'Any time', h1: 'Last hour', h24: 'Last 24 hours', h168: 'Last 7 days', own: 'From … to …', from: 'From', to: 'To', toHelp: 'Empty means until now.', badTime: 'Enter a time after the start.', noTime: 'Enter a date and a time.', ownZone: 'In your time zone, {zone}.', serverTime: 'On the server ({zone}) it is then {time}.', submit: 'Search', clear: 'Clear filters',
    noMatch: 'No line matches these filters.', noMatchCut: 'No line matches in the part of the log that was searched.', cut: 'The log is longer than what was searched, so older lines are missing. Choose a shorter time span to search all of it.', noFollow: '“Follow” is off because the time span has an end.',
  });
  type Log = 'access' | 'error' | 'app' | 'cron';
  const open = openSite();
  const site = $derived(open());
  const { id, config } = open();
  const working = Boolean(config.workers?.length);
  const LOGS: Log[] = hasProcess(config.kind) || working ? ['access', 'error', 'app', 'cron'] : ['access', 'error', 'cron'];
  const log = $derived(LOGS.find((one) => one === page.url.searchParams.get('log')) ?? 'access');
  const nameOf = (one: Log) => (one !== 'app' || config.kind === 'app' ? one : config.kind !== 'php' ? 'workers' : working ? 'phpWorkers' : 'php');
  const SECONDS = 5;
  let lines = $state(200);
  let follow = $state(false);
  const filter = $derived(readFilter(page.url.searchParams, log));
  const following = $derived(follow && !filter.to);
  const query = createQuery(() => ({
    queryKey: keys.sites.sub(id, 'logs', log, lines, filter), queryFn: ({ signal }) => ok(api.GET('/sites/{site_id}/logs', { params: { path: { site_id: id }, query: { log, lines, ...toQuery(filter) } }, signal })),
    refetchInterval: following ? ({ state }) => state.status !== 'error' && SECONDS * 1000 : false, refetchIntervalInBackground: false,
    staleTime: 0, gcTime: 0, placeholderData: (previous, last) => (last?.queryKey.includes(log) ? keepPreviousData(previous) : undefined),
  }));

  /** Lines selected when the pointer went down, because the click on the button may take the selection away. */
  let picked = '';
  function selected(): string {
    const selection = getSelection();
    // A triple click on the last line ends after the log, so one end inside is enough.
    const inLog = [selection?.anchorNode, selection?.focusNode].some((node) => node?.parentElement?.closest('.log'));
    return selection && inLog ? selection.toString().trim() : '';
  }

  const show = (next: Log, wish: LogFilter) => void goto(logAddress(next, wish), { replace: true, reset: false });

  let typed = $derived(filter.search);
  /** The fields for a time span are open, also before one has been entered. */
  let own = $derived(Boolean(filter.from || filter.to));
  let from = $derived(filter.from ? toLocalInput(filter.from) : '');
  let to = $derived(filter.to ? toLocalInput(filter.to) : '');
  let problem = $state<{ from?: string; to?: string }>({});
  const server = serverZone();
  const zone = ownZone();
  const start = $derived(own ? fromLocalInput(from) : NaN);
  const elsewhere = $derived(start && server.current && !sameClock(zone, server.current, start) ? server.current : undefined);
  function chooseSpan(value: string) {
    problem = {};
    if (value === 'own') {
      own = true;
      from ||= toLocalInput(Date.now() / 1000 - 86_400);
    } else {
      own = false;
      show(log, { ...filter, search: typed, hours: SPANS.find((hours) => String(hours) === value), from: 0, to: 0 });
    }
  }
  function search(event: SubmitEvent) {
    event.preventDefault();
    const end = to ? fromLocalInput(to) : 0;
    problem = own ? { ...(!start && { from: t('noTime') }), ...((Number.isNaN(end) || (end && end <= start)) && { to: t('badTime') }) } : {};
    if (problem.from || problem.to) return;
    const next = { ...filter, search: typed, ...(own && { hours: undefined, from: start, to: end }) };
    if (logAddress(log, next) === logAddress(log, filter)) void query.refetch();
    else show(log, next);
  }
  let searchForm: HTMLFormElement;
  /** The button is gone afterwards. */
  function clear() {
    problem = {};
    typed = '';
    own = false;
    show(log, { search: '', from: 0, to: 0 });
    searchForm.querySelector('input')?.focus();
  }
</script>

<svelte:document onpointerdowncapture={() => (picked = selected())} onkeydowncapture={() => (picked = '')} />
{#if site.state === 'failed'}<SiteNotice {site} />{/if}
<div class="flex flex-wrap items-center gap-2">
  <div class="segmented max-w-full overflow-x-auto" role="group" aria-label={t('which')}>
    {#each LOGS as one (one)}<button type="button" aria-pressed={log === one} onclick={() => show(one, filter)}>{t(nameOf(one))}</button>{/each}
  </div>
  <select class="select input-sm ms-auto w-auto" aria-label={t('lines')} bind:value={lines}>
    {#each [200, 500, 2000] as count (count)}<option value={count}>{t('count', { count })}</option>{/each}
  </select>
  <div class="flex items-center gap-2 text-[13px]"><span aria-hidden="true">{t('follow')}</span><Switch label={t('follow')} checked={following} disabled={filter.to > 0} onchange={(on) => { follow = on; if (on) void query.refetch(); }} /></div>
  {const loading = $derived(query.isFetching && !following)}
  <button type="button" class="btn btn-sm" aria-busy={loading} onclick={() => query.refetch()}><Icon name={loading ? 'loader' : 'refresh'} class={loading ? 'spin' : ''} />{t('refresh')}</button>
</div>
<form class="card grid items-start gap-3 p-3 sm:grid-cols-2 {log === 'access' ? 'lg:grid-cols-[minmax(12rem,1fr)_13rem_11rem_auto]' : 'lg:grid-cols-[minmax(12rem,1fr)_11rem_auto]'}" role="search" novalidate onsubmit={search} bind:this={searchForm}>
  <TextField label={t('search')} help={t('searchHelp')} type="search" bind:value={typed} maxlength={200} autocomplete="off" autocapitalize="off" spellcheck={false} />
  {#if log === 'access'}<Select label={t('status')} value={filter.status ?? ''} options={[{ value: '', label: t('anyStatus') }, ...STATUSES.map((value) => ({ value, label: t(`s${value}`) }))]} onchange={({ currentTarget: { value } }) => show(log, { ...filter, search: typed, status: STATUSES.find((one) => one === value) })} />{/if}
  <Select label={t('span')} value={own ? 'own' : String(filter.hours ?? '')} options={[{ value: '', label: t('anyTime') }, ...SPANS.map((hours) => ({ value: String(hours), label: t(`h${hours}`) })), { value: 'own', label: t('own') }]} onchange={({ currentTarget: { value } }) => chooseSpan(value)} />
  <div class="flex flex-wrap gap-2 sm:mt-[1.55rem]"><button type="submit" class="btn"><Icon name="search" />{t('submit')}</button>{#if isFiltered(filter) || own}<button type="button" class="btn btn-ghost" onclick={clear}><Icon name="x" />{t('clear')}</button>{/if}</div>
  {#if own}
    <div class="col-span-full grid items-start gap-3 sm:grid-cols-2 lg:max-w-2xl">
      <TextField label={t('from')} type="datetime-local" bind:value={from} help="{t('ownZone', { zone })}{elsewhere ? ` ${t('serverTime', { zone: elsewhere, time: dateTimeIn(start, elsewhere) })}` : ''}" error={problem.from} />
      <TextField label={t('to')} type="datetime-local" bind:value={to} help={t('toHelp')} error={problem.to} />
    </div>
  {/if}
</form>
<p class="text-[13px] text-muted">{t(`${nameOf(log)}Text`)}{#if filter.to}{' '}{t('noFollow')}{/if}{#if following}{' '}{t('followText', { seconds: SECONDS })}{/if}{#if allowed('explainText')}{' '}{t('explain')}{/if}</p>
{#if query.data}
  {#if query.data.cut}<Notice>{t('cut')}</Notice>{/if}
  <LogView label={t('label', { name: t(nameOf(log)) })} lines={query.data.lines} live={false} filter={false} empty={isFiltered(filter) ? t(query.data.cut ? 'noMatchCut' : 'noMatch') : undefined} class="h-[62dvh] min-h-64 min-w-0">
    {#snippet actions(shown)}{#if shown.length}<ExplainButton kind="log" siteId={id} subject={t('label', { name: t(nameOf(log)) })} text={() => selected() || picked || lastErrors(shown)} />{/if}{/snippet}
  </LogView>
{:else if query.isError}<div class="card"><ErrorState error={query.error} retry={() => query.refetch()} /></div>
{:else}<Skeleton class="h-96" />{/if}
