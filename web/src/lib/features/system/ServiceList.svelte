<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { goto } from '$app/navigation';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Load from '#lib/ui/Load.svelte';
  import Menu, { type MenuItem } from '#lib/ui/Menu.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import { hasJournal } from './journal.ts';
  import { systemOptions, viaTunnel } from './queries.ts';

  type Unit = Schemas['Unit'];
  const t = messages('system.services', {
    label: 'Services', service: 'Service', state: 'State', memory: 'Memory', actions: 'Actions', more: 'Actions for {name}', phpNote: 'PHP, Redis and Memcached run separately for every site; you find them on the page of the site.',
    start: 'Start', restart: 'Restart', reload: 'Reload settings', stop: 'Stop', log: 'Show log', stopTitle: 'Stop {name}?', stopBody: 'Everything that needs it stops working until it is started again.', stopAction: 'Stop {name}',
    stacks: 'An update replaced a version that these stacks still run: {names}. Restart them when it suits you.', docker: 'Open Docker',
    sites: 'These sites still run a version of PHP or of a library that an update replaced: {names}. Restart them on their pages, or install the waiting updates, which does it, too.',
    os: 'Operating system', kernel: 'Kernel', panel: 'Panel', nginx: 'nginx', http3: 'with HTTP/3',
  });
  type Action = Schemas['ServiceAction']['action'];
  const query = createQuery(systemOptions);
  /** The PHP services of Ubuntu stay off on purpose: every site has its own. */
  const shown = (services: Unit[]) => services.filter((unit) => unit.installed && !(/^php.*-fpm$/.test(unit.name) && unit.active === 'inactive'));

  async function control(service: string, action: Action) {
    if (action === 'stop' && !(await confirmAction({ title: t('stopTitle', { name: service }), body: t('stopBody'), action: t('stopAction', { name: service }), danger: true }))) return;
    await attempt(() => startJob(ok(api.POST('/system/service', { body: { service, action } }))));
  }
  function actionsOf({ name, active }: Unit): MenuItem[] {
    const log: MenuItem[] = hasJournal(name) && allowed('readSystemLog') ? [{ label: t('log'), icon: 'logs', run: () => void goto(`/system/log?source=${name}`) }] : [];
    if (active !== 'active') return [{ label: t('start'), icon: 'play', run: () => void control(name, 'start') }, ...log];
    // Without SSH, or without nginx when it serves this page, nobody gets back in.
    const lifeline = name === 'ssh' || (name === 'nginx' && !viaTunnel());
    return [
      { label: t('reload'), icon: 'refresh', run: () => void control(name, 'reload') },
      { label: t('restart'), icon: 'rotate-ccw', run: () => void control(name, 'restart') },
      ...log,
      ...(lifeline ? [] : [{ label: t('stop'), icon: 'square' as const, danger: true, separated: true, run: () => void control(name, 'stop') }]),
    ];
  }
  const columns = $derived<Column<Unit>[]>([
    { key: 'name', label: t('service'), value: (u) => u.name, cell: name },
    { key: 'state', label: t('state'), value: (u) => u.active, cell: status },
    { key: 'memory', label: t('memory'), value: (u) => u.memory || null, cell: memory, num: true },
    ...(allowed('controlService') ? [{ key: 'actions', label: t('actions'), quiet: true, cell: actions, num: true }] : []),
  ]);
</script>

{#snippet name(unit: Unit)}<span class="font-medium">{unit.name}</span>{/snippet}
{#snippet status(unit: Unit)}<State state={unit.active} />{/snippet}
{#snippet memory(unit: Unit)}{unit.memory ? bytes(unit.memory) : '–'}{/snippet}
{#snippet actions(unit: Unit)}<Menu label={t('more', { name: unit.name })} items={actionsOf(unit)} />{/snippet}

<Load {query} rows={6}>
  {#snippet children(system)}
    {#if system.stacks_to_restart?.length}<Notice type="warning">{t('stacks', { names: system.stacks_to_restart.join(', ') })}{#if allowed('listStacks')}{' '}<a class="link" href="/docker">{t('docker')}</a>{/if}</Notice>{/if}
    {#if system.sites_to_restart?.length}<Notice type="warning">{t('sites', { names: system.sites_to_restart.join(', ') })}</Notice>{/if}
    <dl class="card grid grid-cols-[repeat(auto-fit,minmax(min(100%,11rem),1fr))] gap-x-4 gap-y-2 px-4 py-3">
      {#each [[t('os'), system.os], [t('kernel'), system.kernel], [t('panel'), system.panel_version], [t('nginx'), `${system.nginx_version}${system.http3 ? ` ${t('http3')}` : ''}`]] as [term, value] (term)}
        <div class="min-w-0"><dt class="text-xs text-muted">{term}</dt><dd class="text-[13px] break-words">{value || '–'}</dd></div>
      {/each}
    </dl>
    <div>
      <Table label={t('label')} rows={shown(system.services)} {columns} key={(u) => u.name} />
      <p class="mt-2 text-xs text-muted">{t('phpNote')}</p>
    </div>
  {/snippet}
</Load>
