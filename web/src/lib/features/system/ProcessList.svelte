<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { bytes, number } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';

  type Process = Schemas['Process'];
  const t = messages('system.processes', { label: 'Processes', filter: 'Filter processes', pid: 'PID', user: 'User', command: 'Command', cpu: 'CPU', memory: 'Memory', refresh: 'Refresh', read: 'Read' });
  const query = createQuery(() => ({ queryKey: keys.system.processes, queryFn: () => ok(api.GET('/system/processes')), staleTime: 0, gcTime: 30_000 }));
  const columns: Column<Process>[] = [
    { key: 'command', label: t('command'), value: (p) => p.command, cell: command },
    { key: 'user', label: t('user'), value: (p) => p.user, from: 'sm' },
    { key: 'cpu', label: t('cpu'), value: (p) => p.cpu, cell: cpu, num: true },
    { key: 'memory', label: t('memory'), value: (p) => p.memory, cell: memory, num: true },
    { key: 'pid', label: t('pid'), value: (p) => p.pid, cell: pid, num: true, from: 'md' },
  ];
</script>

{#snippet command(process: Process)}<span class="block max-w-[34vw] truncate font-mono text-xs md:max-w-[48vw]" title={process.command}>{process.command}</span>{/snippet}
{#snippet cpu(process: Process)}{number(process.cpu, 1)} %{/snippet}
{#snippet memory(process: Process)}{bytes(process.memory)}{/snippet}
{#snippet pid(process: Process)}{process.pid}{/snippet}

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
