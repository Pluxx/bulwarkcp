<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { jobOver, startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { countState, findingKey, sortFindings, type Finding } from './repair.ts';

  const t = messages('system.repair', {
    about: 'Compares services, files and sites on this server with the settings of the panel. Looking changes nothing.', look: 'Look now', fix: 'Put right', busy: 'Working…', checked: 'Last look:',
    never: 'Not looked yet', fine: 'Everything matches the settings of the panel', open: 'One difference can be put right|{count} differences can be put right', byHand: 'One needs you|{count} need you', fixed: 'One was put right|{count} were put right',
    title: 'Put right what differs?', body: 'Services, files and rights on this server are set back to the settings of the panel. Changes that were made by hand to files of the panel are replaced. Services may restart.', action: 'Put right', renewed: 'The list was old, so the panel looked again. Check it, then choose “Put right”.',
    server: 'Server', findings: 'Differences', where: 'Where', area: 'Area', name: 'Name', problem: 'Problem', state: 'State',
  });
  const areaName = messages('system.repair.areas', { service: 'Service', file: 'File', unit: 'systemd unit', rights: 'Rights', user: 'User', database: 'Database', site: 'Site' });
  const problemName = messages('system.repair.problems', { missing: 'Missing', changed: 'Changed', stopped: 'Not running', failed: 'Failed', wrong_rights: 'Wrong owner or rights', unreadable: 'Can’t be read' });
  const stateName = messages('system.repair.states', { open: 'Open', fixed: 'Put right', by_hand: 'By hand' });
  /** What to do about a finding that the panel can't put right. */
  const advice = messages('system.repair.advice', {
    service: 'Read its log under System, Log, fix the cause and start the service again.', file: 'Compare the file with a backup and correct it on the server.', unit: 'Check it on the server with “systemctl status”.', rights: 'Correct the owner and the rights on the server.',
    user: 'Restore the site from a backup, which creates its user again.', database: 'Import a dump into a new database, or drop this one under Databases.', site: 'Open the site, read its error and save its settings again.',
  });
  const LOOK = { open: 'warning', by_hand: 'warning', fixed: 'done' } as const;

  const query = createQuery(() => ({ queryKey: keys.system.repair, queryFn: () => ok(api.GET('/repair')) }));
  let busy = $state(false);

  /** The server refuses to put right what nobody has seen: a list may be 10 minutes old. */
  const isOld = () => Date.now() / 1000 - (query.data?.checked_at ?? 0) > 9 * 60 || query.data?.fixed;
  async function putRight() {
    if (!isOld()) return run(true);
    if (await run(false)) toast(t('renewed'));
  }
  async function run(fix: boolean) {
    if (busy || (fix && !(await confirmAction({ title: t('title'), body: t('body'), action: t('action'), danger: true })))) return;
    busy = true;
    const done = await attempt(async () => {
      await jobOver(await startJob(ok(api.POST('/repair', { body: { fix } })), { log: fix }));
      await queryClient.invalidateQueries({ queryKey: keys.system.repair });
    });
    busy = false;
    return done;
  }
  const columns: Column<Finding>[] = [
    { key: 'where', label: t('where'), value: ({ site_id, site }) => (site_id ? site : t('server')), cell: where, from: 'sm' },
    { key: 'name', label: t('name'), value: ({ name }) => name, cell: name },
    { key: 'area', label: t('area'), value: ({ area }) => areaName(area), from: 'md' },
    { key: 'problem', label: t('problem'), value: ({ problem }) => problemName(problem), from: 'sm' },
    { key: 'state', label: t('state'), value: ({ state }) => stateName(state), cell: state },
  ];
</script>

{#snippet where({ site_id, site }: Finding)}{#if site_id}<a class="link" href="/sites/{site_id}">{site}</a>{:else}{t('server')}{/if}{/snippet}
{#snippet name(finding: Finding)}
  <span class="font-mono text-xs break-all">{finding.name}</span>
  {#if finding.state === 'by_hand'}<p class="mt-0.5 max-w-prose text-xs text-muted">{advice(finding.area)}</p>{/if}
{/snippet}
{#snippet state(finding: Finding)}<State state={LOOK[finding.state]} label={stateName(finding.state)} />{/snippet}
{#snippet lookButton()}
  <button type="button" class="btn btn-sm" aria-disabled={busy} onclick={() => run(false)}><Icon name={busy ? 'loader' : 'search'} class={busy ? 'spin' : ''} />{t(busy ? 'busy' : 'look')}</button>
{/snippet}

<p class="max-w-2xl text-[13px] text-muted">{t('about')}</p>
<Load {query} rows={5}>
  {#snippet children({ checked_at, findings })}
    {#if !checked_at}
      <div class="card"><EmptyState icon="wrench" title={t('never')}>{#if allowed('startRepair')}{@render lookButton()}{/if}</EmptyState></div>
    {:else}
      {const open = $derived(countState(findings, 'open'))}
      {const byHand = $derived(countState(findings, 'by_hand'))}
      {const fixed = $derived(countState(findings, 'fixed'))}
      <div class="card flex flex-wrap items-center gap-x-5 gap-y-2 px-4 py-3 text-[13px]">
        {#if !open && !byHand}<p class="flex items-center gap-1.5"><Icon name="circle-check" class="text-success" />{t('fine')}</p>{/if}
        {#if open}<p class="flex items-center gap-1.5"><Icon name="triangle-alert" class="text-warning" />{t('open', { count: open })}</p>{/if}
        {#if byHand}<p class="flex items-center gap-1.5"><Icon name="user" class="text-warning" />{t('byHand', { count: byHand })}</p>{/if}
        {#if fixed}<p class="flex items-center gap-1.5"><Icon name="check" class="text-success" />{t('fixed', { count: fixed })}</p>{/if}
        <p class="text-xs text-muted">{t('checked')} <Time at={checked_at} /></p>
        {#if allowed('startRepair')}
          <div class="ms-auto flex flex-wrap gap-2">
            {@render lookButton()}
            {#if open}<button type="button" class="btn btn-sm btn-primary" disabled={busy} onclick={putRight}><Icon name="wrench" />{t('fix')}</button>{/if}
          </div>
        {/if}
      </div>
      {#if findings.length}<Table label={t('findings')} rows={sortFindings(findings)} {columns} key={findingKey} step={50} />{/if}
    {/if}
  {/snippet}
</Load>
