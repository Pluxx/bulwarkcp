<script lang="ts">
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { api, ok } from '#lib/api/client.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { jobOver, startJob } from '#lib/jobs.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import type { IconName } from '#lib/ui/icons.ts';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import AiPart from './AiPart.svelte';
  import CountTable from './CountTable.svelte';
  import { amount, DAYS_TO_COMPARE, groupCounts, keyOf, SIGN, type Count, type Verdict } from './logcheck.ts';
  import SiteName from './SiteName.svelte';

  type Result = Schemas['LogCheckResult'];
  const t = messages('logcheck.result', {
    ok: 'Nothing unusual', suspicious: 'Worth a look', critical: 'Needs attention now', checked: 'Checked', covers: 'It covers the last hour.|It covers the last {count} hours.', next: 'Next check:', soon: 'The first check starts in a moment.', run: 'Check now', running: 'Checking…',
    withoutAi: 'Checks started by hand don’t ask the AI.', byHand: 'Started by hand. An open alert stays until a planned check.', hand: 'by hand',
    raised: 'The fixed rules found less; the AI rated it higher.', truncated: 'A log was too large to read completely, so some numbers are too low.',
    none: 'No check yet', noneText: 'A check counts sign-ins, errors and attacks in the logs. No line of a log is stored.', first: 'No comparison yet', firstText: 'What is usual on this server is known after three days with a planned check. Until then only clear signs count as unusual.',
    findings: 'Unusual', findingsText: 'Compared with the usual value of the last 30 days', access: 'Sign-ins and access', system: 'Server and panel', sites: 'Sites', filter: 'Filter sites and numbers', what: 'Counted', site: 'Site', now: 'Now', usual: 'Usual', unknown: 'Not known yet',
    earlier: 'Earlier checks', time: 'Time', hours: 'Hours', result: 'Result', ai: 'AI', off: 'Not asked', waiting: 'Waiting', done: 'Answered', failed: 'No answer', all: 'Show all {count}',
  });
  const LOOK: Record<Verdict, [IconName, string]> = { ok: ['circle-check', 'text-success'], suspicious: ['triangle-alert', 'text-warning'], critical: ['circle-alert', 'text-danger'] };
  let { page }: { page: Schemas['LogCheckPage'] } = $props();
  const last = $derived(page.last);
  const groups = $derived(groupCounts(last?.counts ?? []));
  let started = $state(false);
  const running = $derived(started || page.running);

  async function run() {
    started = true;
    await attempt(async () => jobOver(await startJob(ok(api.POST('/log-check')))));
    started = false;
  }
  /** Up to 130 are stored. */
  const FEW = 10;
  let showAll = $state(false);
  const siteColumns: Column<Count>[] = [
    { key: 'site', label: t('site'), value: (c) => c.site, cell: siteCell },
    { key: 'what', label: t('what'), value: (c) => c.title },
    { key: 'now', label: t('now'), value: (c) => c.now, cell: nowCell, num: true },
    { key: 'usual', label: t('usual'), value: (c) => c.usual, cell: usualCell, num: true, from: 'sm' },
  ];
  const earlierColumns: Column<Result>[] = [
    { key: 'at', label: t('time'), value: (r) => r.at, cell: timeCell },
    { key: 'verdict', label: t('result'), value: (r) => ['critical', 'suspicious', 'ok'].indexOf(r.verdict), cell: verdictCell },
    { key: 'hours', label: t('hours'), value: (r) => r.hours, num: true, from: 'sm' },
    { key: 'ai', label: t('ai'), value: (r) => t(r.ai_state), from: 'sm' },
  ];
  const planned = $derived(page.next_at > Date.now() / 1000);
</script>

{#snippet siteCell(count: Count)}<SiteName {count} />{/snippet}
{#snippet nowCell(count: Count)}{amount(count.now, count)}{/snippet}
{#snippet usualCell(count: Count)}{#if count.usual === undefined}<span aria-hidden="true">–</span><span class="sr-only">{t('unknown')}</span>{:else}{amount(count.usual, count)}{/if}{/snippet}
{#snippet timeCell(result: Result)}<Time at={result.at} exact />{#if !result.planned} <span class="text-xs text-muted">({t('hand')})</span>{/if}{/snippet}
{#snippet verdictCell(result: Result)}<State state={SIGN[result.verdict]} label={t(result.verdict)} />{/snippet}
{#snippet button()}
  <button type="button" class="btn btn-sm" aria-disabled={running} onclick={() => !running && run()}><Icon name={running ? 'loader' : 'refresh'} class={running ? 'spin' : ''} />{running ? t('running') : t('run')}</button>
{/snippet}
{#snippet next()}{t('next')} <Time at={page.next_at} exact />{/snippet}

{#if !last}
  <div class="card"><EmptyState icon="logs" title={t('none')} text={t('noneText')}><div class="grid justify-items-center gap-3"><p class="text-[13px]">{#if planned}{@render next()}{:else}{t('soon')}{/if}</p>{@render button()}</div></EmptyState></div>
{:else}
  {const [icon, tone] = $derived(LOOK[last.result.verdict])}
  <section class="card flex flex-wrap items-center gap-x-4 gap-y-3 px-4 py-4" aria-labelledby="logcheck-verdict">
    <Icon name={icon} class="size-7 {tone}" />
    <div class="min-w-0 flex-1 basis-60">
      <h2 id="logcheck-verdict" class="text-[17px] font-semibold">{t(last.result.verdict)}</h2>
      <p class="text-[13px] text-muted">{t('checked')} <Time at={last.result.at} />. {t('covers', { count: last.result.hours })}</p>
      {#if planned}<p class="text-[13px] text-muted">{@render next()}</p>{/if}
      {#if !last.result.planned}<p class="text-[13px] text-muted">{t('byHand')}</p>
      {:else if page.settings.ai}<p class="text-[13px] text-muted">{t('withoutAi')}</p>{/if}
      {#if last.result.verdict !== last.result.rules}<p class="text-[13px]">{t('raised')}</p>{/if}
    </div>
    {@render button()}
  </section>
  {#if last.result.truncated}<Notice type="warning">{t('truncated')}</Notice>{/if}
  {#if last.days < DAYS_TO_COMPARE}<Notice><p class="font-medium">{t('first')}</p><p>{t('firstText')}</p></Notice>{/if}
  {#if groups.findings.length}
    <Section title={t('findings')} text={last.days < DAYS_TO_COMPARE ? undefined : t('findingsText')}><CountTable label={t('findings')} counts={groups.findings} verdicts /></Section>
  {/if}
  <AiPart {page} check={last} />
  {#if groups.access.length || groups.system.length}
    <div class="grid items-start gap-4 lg:grid-cols-2">
      {#each ['access', 'system'] as const as group (group)}{#if groups[group].length}<Section title={t(group)}><CountTable label={t(group)} counts={groups[group]} /></Section>{/if}{/each}
    </div>
  {/if}
  {#if groups.sites.length}
    <div class="grid gap-2"><h2 class="text-[15px] font-semibold">{t('sites')}</h2><Table label={t('sites')} rows={groups.sites} columns={siteColumns} key={keyOf} filter={t('filter')} /></div>
  {/if}
  {#if page.earlier.length}
    <div class="grid gap-2"><h2 class="text-[15px] font-semibold">{t('earlier')}</h2><Table label={t('earlier')} rows={showAll ? page.earlier : page.earlier.slice(0, FEW)} columns={earlierColumns} key={(r) => r.id} />{#if !showAll && page.earlier.length > FEW}<div><button type="button" class="btn btn-sm" onclick={() => (showAll = true)}>{t('all', { count: page.earlier.length })}</button></div>{/if}</div>
  {/if}
{/if}
