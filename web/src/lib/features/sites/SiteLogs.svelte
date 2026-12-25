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
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import Switch from '#lib/ui/Switch.svelte';
  import { hasProcess, openSite } from './site.ts';
  import SiteNotice from './SiteNotice.svelte';

  const t = messages('sites.logs', {
    which: 'Log', access: 'Visits', error: 'Web server errors', php: 'PHP errors', app: 'App output', cron: 'Cron', lines: 'Lines', count: '{count} lines', refresh: 'Refresh', label: 'Log: {name}', follow: 'Follow', followText: 'New lines appear every {seconds} seconds, except while this tab is hidden.', explain: '“Explain” sends the lines you selected to the assistant, or else the last errors.',
    accessText: 'Every request to this site. Visitors’ addresses are shortened.', errorText: 'What the web server could not do, e.g. missing files or an app that did not answer.', phpText: 'Errors and other output of PHP.', appText: 'What your app writes while it runs.', cronText: 'What your scheduled commands print.',
  });
  type Log = 'access' | 'error' | 'app' | 'cron';
  const open = openSite();
  const site = $derived(open());
  const { id, config } = open();
  const LOGS: Log[] = hasProcess(config.kind) ? ['access', 'error', 'app', 'cron'] : ['access', 'error', 'cron'];
  const log = $derived(LOGS.find((one) => one === page.url.searchParams.get('log')) ?? 'access');
  const nameOf = (one: Log) => (one === 'app' && config.kind === 'php' ? 'php' : one);
  const SECONDS = 5;
  let lines = $state(200);
  let follow = $state(false);
  const query = createQuery(() => ({
    queryKey: keys.sites.sub(id, 'logs', log, lines), queryFn: () => ok(api.GET('/sites/{site_id}/logs', { params: { path: { site_id: id }, query: { log, lines } } })),
    refetchInterval: follow ? ({ state }) => state.status !== 'error' && SECONDS * 1000 : false, refetchIntervalInBackground: false,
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

  const choose = (next: Log) => goto(`?log=${next}`, { replace: true, reset: false });
</script>

<svelte:document onpointerdowncapture={() => (picked = selected())} onkeydowncapture={() => (picked = '')} />
{#if site.state === 'failed'}<SiteNotice {site} />{/if}
<div class="flex flex-wrap items-center gap-2">
  <div class="segmented max-w-full overflow-x-auto" role="group" aria-label={t('which')}>
    {#each LOGS as one (one)}<button type="button" aria-pressed={log === one} onclick={() => choose(one)}>{t(nameOf(one))}</button>{/each}
  </div>
  <select class="select input-sm ms-auto w-auto" aria-label={t('lines')} bind:value={lines}>
    {#each [200, 500, 2000] as count (count)}<option value={count}>{t('count', { count })}</option>{/each}
  </select>
  <div class="flex items-center gap-2 text-[13px]"><span aria-hidden="true">{t('follow')}</span><Switch label={t('follow')} checked={follow} onchange={(on) => { follow = on; if (on) void query.refetch(); }} /></div>
  {const loading = $derived(query.isFetching && !follow)}
  <button type="button" class="btn btn-sm" aria-busy={loading} onclick={() => query.refetch()}><Icon name={loading ? 'loader' : 'refresh'} class={loading ? 'spin' : ''} />{t('refresh')}</button>
</div>
<p class="text-[13px] text-muted">{t(`${nameOf(log)}Text`)}{#if follow}{' '}{t('followText', { seconds: SECONDS })}{/if}{#if allowed('explainText')}{' '}{t('explain')}{/if}</p>
{#if query.data}<LogView label={t('label', { name: t(nameOf(log)) })} lines={query.data.lines} live={false} class="h-[62dvh] min-h-64 min-w-0">
    {#snippet actions(shown)}{#if shown.length}<ExplainButton kind="log" siteId={id} subject={t('label', { name: t(nameOf(log)) })} text={() => selected() || picked || lastErrors(shown)} />{/if}{/snippet}
  </LogView>
{:else if query.isError}<div class="card"><ErrorState error={query.error} retry={() => query.refetch()} /></div>
{:else}<Skeleton class="h-96" />{/if}
