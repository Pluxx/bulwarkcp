<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Menu from '#lib/ui/Menu.svelte';
  import State from '#lib/ui/State.svelte';
  import Switch from '#lib/ui/Switch.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { historyOf } from '../history/history.ts';
  import { run } from './actions.ts';
  import CronDialog from './CronDialog.svelte';
  import CronResult from './CronResult.svelte';
  import OnceState from './OnceState.svelte';
  import { joinCommand } from './draft.ts';
  import { cronInput, describeRuns, isSpent, unixTime } from './schedule.ts';
  import { openSite } from './site.ts';

  const t = messages('sites.cron', {
    about: 'Commands that run by themselves at set times, for example to send queued mails or clean up. Repeating times are in the server’s time zone, a single one is in yours.', label: 'Scheduled commands', name: 'Name', schedule: 'When', last: 'Last run', next: 'Next run', active: 'Active', actions: 'Actions', add: 'Add command',
    none: 'No scheduled commands yet', noneText: 'Many apps need one, for example WordPress, TYPO3 and Laravel.', off: 'Switched off', run: 'Run now', edit: 'Edit', log: 'Show output', remove: 'Delete', more: 'Actions for {name}', toggle: '“{name}” is active', history: 'History',
    failed: 'failed', removeTitle: 'Delete “{name}”?', removeBody: 'The command no longer runs. This cannot be undone.', removeAction: 'Delete command',
  });
  type Cron = Schemas['CronJob'];
  const { id } = openSite()();
  const params = { path: { site_id: id } };
  const key = keys.sites.sub(id, 'cron');
  const query = createQuery(() => ({ queryKey: key, queryFn: () => ok(api.GET('/sites/{site_id}/cron', { params })) }));
  const refresh = () => queryClient.invalidateQueries({ queryKey: key });
  let editing = $state.raw<Cron | 'new'>();

  const one = (cron: Cron) => ({ params: { path: { site_id: id, id: cron.id } } });
  async function toggle(cron: Cron, enabled: boolean) {
    if (await run(ok(api.PUT('/sites/{site_id}/cron/{id}', { ...one(cron), body: { ...cronInput(cron), enabled } })))) await refresh();
  }
  async function remove(cron: Cron) {
    if (!(await confirmAction({ title: t('removeTitle', { name: cron.name }), body: t('removeBody'), action: t('removeAction'), danger: true }))) return;
    if (await run(ok(api.DELETE('/sites/{site_id}/cron/{id}', one(cron))))) await refresh();
  }
  const may = $derived(allowed('updateCron'));
  const columns = $derived<Column<Cron>[]>([
    { key: 'name', label: t('name'), value: (cron) => cron.name, cell: name },
    { key: 'schedule', label: t('schedule'), value: (cron) => describeRuns(cron), from: 'md' },
    { key: 'last', label: t('last'), value: (cron) => unixTime(cron.last_run), cell: last, from: 'sm' },
    { key: 'next', label: t('next'), value: (cron) => unixTime(cron.next_run), cell: next, from: 'lg' },
    ...(may ? ([{ key: 'active', label: t('active'), quiet: true, cell: active }, { key: 'actions', label: t('actions'), quiet: true, cell: actions, num: true }] satisfies Column<Cron>[]) : []),
  ]);
</script>

{#snippet name(cron: Cron)}
  <span class="block font-medium">{cron.name}</span>
  <span class="block font-mono text-xs break-all text-muted">{joinCommand(cron.command)}</span>
  <span class="block text-xs text-muted md:hidden">{describeRuns(cron)}</span>
  {#if isSpent(cron)}<span class="mt-0.5 block lg:hidden"><OnceState {cron} /></span>{/if}
  {#if cron.result && cron.result !== 'success' && cron.result !== 'running'}<span class="block sm:hidden"><State state="failed" label="{t('last')}: {t('failed')}" /></span>{/if}
{/snippet}
{#snippet last(cron: Cron)}<CronResult {cron} />{/snippet}
{#snippet next(cron: Cron)}{#if isSpent(cron)}<OnceState {cron} />{:else if !cron.enabled}<span class="text-subtle">{t('off')}</span>{:else if unixTime(cron.next_run)}<Time at={unixTime(cron.next_run)} />{:else}–{/if}{/snippet}
{#snippet active(cron: Cron)}{#if isSpent(cron)}<span class="text-subtle">–</span>{:else}<Switch label={t('toggle', { name: cron.name })} checked={cron.enabled} onchange={(on) => toggle(cron, on)} />{/if}{/snippet}
{#snippet actions(cron: Cron)}
  <Menu
    label={t('more', { name: cron.name })}
    items={[
      { label: t('run'), icon: 'play', run: () => void run(ok(api.POST('/sites/{site_id}/cron/{id}/run', one(cron))), { log: true }) },
      { label: t('edit'), icon: 'pencil', run: () => (editing = cron) },
      ...(allowed('listRevisions') ? [{ label: t('history'), icon: 'history' as const, href: historyOf('cron', cron.id) }] : []),
      { label: t('log'), icon: 'logs', href: `/sites/${id}/logs?log=cron` },
      { label: t('remove'), icon: 'trash', danger: true, run: () => void remove(cron), separated: true },
    ]}
  />
{/snippet}

<p class="max-w-3xl text-[13px] text-muted">{t('about')}</p>
<Load {query} rows={4}>
  {#snippet children(list)}
    <Table label={t('label')} rows={list} {columns} key={(cron) => cron.id}>
      {#snippet toolbar()}{#if may}<button type="button" class="btn btn-sm btn-primary" onclick={() => (editing = 'new')}><Icon name="plus" />{t('add')}</button>{/if}{/snippet}
      {#snippet empty()}<EmptyState icon="calendar-time" title={t('none')} text={t('noneText')} />{/snippet}
    </Table>
  {/snippet}
</Load>
{#if editing}<CronDialog cron={editing === 'new' ? undefined : editing} onclose={() => (editing = undefined)} ondone={refresh} />{/if}
