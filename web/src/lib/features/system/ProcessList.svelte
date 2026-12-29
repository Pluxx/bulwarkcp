<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { bytes, number } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Menu from '#lib/ui/Menu.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';

  type Process = Schemas['Process'];
  const t = messages('system.processes', { label: 'Processes', filter: 'Filter processes', pid: 'PID', user: 'User', command: 'Command', cpu: 'CPU', memory: 'Memory', refresh: 'Refresh', read: 'Read',
    actions: 'Actions', more: 'Actions for process {pid}', end: 'End…', kill: 'End at once…', endTitle: 'End process {pid}?', endBody: '{command}, of {user}. The program is asked to finish its work and to stop. If it belongs to a service, it may start again.', endAction: 'End process', killBody: '{command}, of {user}. The program stops in the middle of its work, and what it has not saved is lost. Try “End” first.', killAction: 'End at once',
  });
  const query = createQuery(() => ({ queryKey: keys.system.processes, queryFn: () => ok(api.GET('/system/processes')), staleTime: 0, gcTime: 30_000 }));
  async function end({ pid, started, command, user }: Process, force: boolean) {
    const names = { command: command.length > 120 ? `${command.slice(0, 120)}…` : command, user };
    if (!(await confirmAction({ title: t('endTitle', { pid: String(pid) }), body: force ? t('killBody', names) : t('endBody', names), action: force ? t('killAction') : t('endAction'), danger: true }))) return;
    await attempt(() => ok(api.POST('/system/processes/end', { body: { pid, started: started!, force } })));
    await query.refetch(); // also after an error: it may have ended by itself
  }
  const columns: Column<Process>[] = [
    { key: 'command', label: t('command'), value: (p) => p.command, cell: command },
    { key: 'user', label: t('user'), value: (p) => p.user, from: 'sm' },
    { key: 'cpu', label: t('cpu'), value: (p) => p.cpu, cell: cpu, num: true },
    { key: 'memory', label: t('memory'), value: (p) => p.memory, cell: memory, num: true, from: 'sm' },
    { key: 'pid', label: t('pid'), value: (p) => p.pid, cell: pid, num: true, from: 'md' },
    ...(allowed('endProcess') ? [{ key: 'actions', label: t('actions'), quiet: true, num: true, cell: actions }] : []),
  ];
</script>

{#snippet command(process: Process)}<span class="block max-w-[40vw] truncate font-mono text-xs md:max-w-[48vw]" data-tip={process.command}>{process.command}</span>{/snippet}
{#snippet cpu(process: Process)}{number(process.cpu, 1)} %{/snippet}
{#snippet memory(process: Process)}{bytes(process.memory)}{/snippet}
{#snippet pid(process: Process)}{process.pid}{/snippet}
{#snippet actions(process: Process)}{#if process.endable && process.started}<Menu label={t('more', { pid: String(process.pid) })} items={[{ label: t('end'), icon: 'square', run: () => void end(process, false) }, { label: t('kill'), icon: 'x', danger: true, run: () => void end(process, true) }]} />{/if}{/snippet}

<Load {query} rows={10}>
  {#snippet children(rows)}
    <Table label={t('label')} {rows} {columns} key={(p) => p.pid} filter={t('filter')} sort={{ key: 'cpu', down: true }}>
      {#snippet toolbar()}
        <span class="text-xs text-subtle max-sm:hidden">{t('read')} <Time at={query.dataUpdatedAt / 1000} /></span>
        <button type="button" class="btn btn-sm" disabled={query.isFetching} onclick={() => query.refetch()}><Icon name="refresh" class={query.isFetching ? 'spin' : ''} />{t('refresh')}</button>
      {/snippet}
    </Table>
  {/snippet}
</Load>
