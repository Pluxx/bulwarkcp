<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { PLAN_STATES, planState, plansOptions, targetsOptions, type Plan, type PlanState } from './backup.ts';
  import NoBackups from './NoBackups.svelte';

  const t = messages('backups.table', {
    label: 'Backups of all sites', filter: 'Filter sites', site: 'Site', state: 'State', last: 'Last good backup', hour: 'Every day at', target: 'Target', nothing: 'None',
    failed: 'Last run failed', second: 'Second backup failed', none: 'No backups', off: 'Schedule off', never: 'Not run yet', good: 'OK', noTarget: 'There is no place for backups yet.', addTarget: 'Add a target', askTarget: 'An admin can add one under Backups, Targets.',
  });
  type Row = { id: number; domain: string; state: PlanState; plan?: Plan };
  let { sites }: { sites: Schemas['SiteSummary'][] } = $props();
  const plans = createQuery(() => plansOptions());
  const targets = createQuery(() => targetsOptions());

  const LOOK = { failed: 'failed', second: 'warning', none: 'warning', off: 'disabled', never: 'pending', good: 'ok' } as const;
  const rowsOf = (all: Schemas['SiteBackupPlan'][]): Row[] => sites.map(({ id, domain }) => ({ id, domain, state: planState(all, id), plan: all.find((one) => one.site_id === id)?.plan }));
  const hour = ({ plan }: Row) => (plan?.enabled ? `${String(plan.hour).padStart(2, '0')}:00` : '');
  const target = ({ plan }: Row) => [plan?.target_id, plan?.second_target_id].flatMap((wanted) => targets.data?.find(({ id }) => id === wanted)?.name ?? []).join(', ');
  const columns: Column<Row>[] = [
    { key: 'site', label: t('site'), value: (row) => row.domain, cell: name },
    { key: 'state', label: t('state'), value: (row) => PLAN_STATES.indexOf(row.state), cell: state },
    { key: 'last', label: t('last'), value: (row) => row.plan?.last_ok_at || null, cell: last, from: 'sm' },
    { key: 'hour', label: t('hour'), value: hour, from: 'md' },
    { key: 'target', label: t('target'), value: target, from: 'md' },
  ];
</script>

{#snippet name(row: Row)}<a class="link font-medium break-all" href="/backups?site={row.id}">{row.domain}</a>{/snippet}
{#snippet state(row: Row)}<State state={LOOK[row.state]} label={t(row.state)} />{/snippet}
{#snippet last(row: Row)}{#if row.plan?.last_ok_at}<Time at={row.plan.last_ok_at} />{:else}<span class="text-subtle">{t('nothing')}</span>{/if}{/snippet}

{#if targets.data?.length === 0}
  <Notice type="warning">{t('noTarget')} {#if allowed('createBackupTarget')}<a class="link" href="/backups/targets">{t('addTarget')}</a>{:else}{t('askTarget')}{/if}</Notice>
{:else if targets.data}<NoBackups />{/if}
<Load query={plans}>
  {#snippet children(all)}
    <Table label={t('label')} rows={rowsOf(all)} {columns} key={(row) => row.id} filter={sites.length > 8 ? t('filter') : undefined} sort={{ key: 'state', down: false }} />
  {/snippet}
</Load>
