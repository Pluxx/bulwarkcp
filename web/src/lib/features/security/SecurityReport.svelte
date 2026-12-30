<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { SvelteSet } from 'svelte/reactivity';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import ExplainButton from '#lib/features/assistant/ExplainButton.svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { jobOver, startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed, can } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Section from '#lib/ui/Section.svelte';
  import State from '#lib/ui/State.svelte';

  type Check = Schemas['SecurityCheck'];
  const t = messages('security.report', {
    score: 'Security score', of: '{score} of 100', open: 'one check needs attention|{count} checks need attention', fine: 'Every check is in order', attention: 'Needs attention', order: 'In order', orderCount: 'one check|{count} checks', why: 'Why it matters',
    refresh: 'Check again', unknown: 'Not known',
  });
  const linkName = messages('security.links', { firewall: 'Open Firewall', https: 'Open Certificates', backups: 'Open Backups', second_factor: 'Open Settings', auto_updates: 'Open Settings', panel: 'Open Access settings', updates: 'Show updates', holes: 'Show holes', 'wordpress-holes': 'Show holes' });
  /** Where to act on a check. Settings and firewall are for admins. */
  const LINKS: Record<string, string> = { firewall: '/firewall', https: '/certificates', backups: '/backups', second_factor: '/settings', auto_updates: '/settings', panel: '/settings/access', updates: '/system/updates', holes: '#holes', 'wordpress-holes': '#wordpress-holes' };
  const RANK = ['critical', 'warning', 'unknown'];
  const query = createQuery(() => ({ queryKey: keys.security, queryFn: () => ok(api.GET('/security')) }));

  const linkOf = ({ id }: Check) => (LINKS[id] && (can('admin') || !/^\/(settings|firewall)/.test(LINKS[id])) ? LINKS[id] : undefined);
  /** Checks whose fix is asked for or runs. */
  const fixing = new SvelteSet<string>();
  async function fix({ id }: Check) {
    if (fixing.has(id)) return;
    fixing.add(id);
    await attempt(async () => jobOver(await startJob(ok(api.POST('/security/{check}/fix', { params: { path: { check: id } } })), { log: true })));
    fixing.delete(id);
  }
</script>

{#snippet text(check: Check)}
  <h3 class="text-[13px] font-semibold">{check.title}</h3>
  <p class="text-[13px]">{check.detail}</p>
{/snippet}

<Load {query} rows={8}>
  {#snippet children(report)}
    {const open = $derived(report.checks.filter((c) => c.state !== 'ok').sort((a, b) => RANK.indexOf(a.state) - RANK.indexOf(b.state)))}
    <div class="card flex flex-wrap items-center gap-x-6 gap-y-2 px-4 py-3">
      <p><span class="block text-xs text-muted">{t('score')}</span><span class="text-[17px] font-semibold tabular-nums">{t('of', { score: report.score })}</span></p>
      <p class="flex items-center gap-1.5 text-[13px]"><Icon name={open.length ? 'triangle-alert' : 'circle-check'} class={open.length ? 'text-warning' : 'text-success'} />{open.length ? t('open', { count: open.length }) : t('fine')}</p>
      <button type="button" class="btn btn-sm ms-auto" disabled={query.isFetching} onclick={() => query.refetch()}><Icon name="refresh" class={query.isFetching ? 'spin' : ''} />{t('refresh')}</button>
    </div>
    {#if open.length}
      <Section title={t('attention')}>
        <ul class="divide-y divide-border">
          {#each open as check (check.id)}
            <li class="grid gap-x-4 gap-y-2 px-4 py-3 md:grid-cols-[6.5rem_1fr_auto]">
              <div><State state={check.state} label={check.state === 'unknown' ? t('unknown') : undefined} /></div>
              <div class="min-w-0 max-w-2xl">
                {@render text(check)}
                <p class="mt-1 text-xs text-muted"><span class="font-medium">{t('why')}:</span> {check.why}</p>
              </div>
              <div class="flex flex-wrap items-start gap-2 md:justify-end">
                <ExplainButton kind="security" text={`${check.title}\n${check.detail}\n${check.why}`} subject={check.title} />
                {#if linkOf(check)}<a class="btn btn-sm" href={linkOf(check)}>{linkName(check.id as 'firewall')}</a>{/if}
                {#if check.fix && allowed('fixSecurityCheck')}<button type="button" class="btn btn-sm" disabled={fixing.has(check.id)} onclick={() => fix(check)}><Icon name={fixing.has(check.id) ? 'loader' : 'wrench'} class={fixing.has(check.id) ? 'spin' : ''} />{check.fix}</button>{/if}
              </div>
            </li>
          {/each}
        </ul>
      </Section>
    {/if}
    {#if open.length < report.checks.length}
      <Section title={t('order')} text={t('orderCount', { count: report.checks.length - open.length })} folded>
        <ul class="divide-y divide-border">
          {#each report.checks.filter((c) => c.state === 'ok') as check (check.id)}
            <li class="grid gap-x-4 gap-y-1 px-4 py-2.5 md:grid-cols-[6.5rem_1fr]">
              <div><State state="ok" /></div>
              <div class="min-w-0 max-w-2xl">{@render text(check)}<p class="text-xs text-muted">{check.why}</p></div>
            </li>
          {/each}
        </ul>
      </Section>
    {/if}
  {/snippet}
</Load>
