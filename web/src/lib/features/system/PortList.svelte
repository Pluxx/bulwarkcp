<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import Load from '#lib/ui/Load.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import { reachOf } from './ports.ts';
  import { tip } from '#lib/ui/tip.ts';

  type Listener = Schemas['Listener'];
  const t = messages('system.ports', {
    label: 'Open ports', filter: 'Filter ports', port: 'Port', process: 'Program', reach: 'Listens on', local: 'This server only', every: 'Every network', one: 'Only {address}',
    note: 'Programs that wait for connections. A port that listens on every network can still be closed to the outside:', firewall: 'see the firewall',
  });
  const query = createQuery(() => ({ queryKey: keys.system.ports, queryFn: () => ok(api.GET('/system/ports')) }));
  const reach = ({ address }: Listener) => {
    const kind = reachOf(address);
    return kind === 'one' ? t('one', { address }) : t(kind);
  };
  const columns: Column<Listener>[] = [
    { key: 'port', label: t('port'), value: (l) => l.port, cell: port },
    { key: 'process', label: t('process'), value: (l) => l.process },
    { key: 'reach', label: t('reach'), value: reach, cell: listens },
  ];
</script>

{#snippet port(listener: Listener)}<span class="font-medium tabular-nums">{listener.port}</span> <span class="text-xs text-subtle">{listener.protocol}</span>{/snippet}
{#snippet listens(listener: Listener)}<span class={reachOf(listener.address) === 'local' ? 'text-muted' : ''} {...tip(listener.address)}>{reach(listener)}</span>{/snippet}

<p class="text-[13px] text-muted">{t('note')} <a class="link" href="/firewall">{t('firewall')}</a>.</p>
<Load {query}>
  {#snippet children(rows)}<Table label={t('label')} {rows} {columns} key={(l) => `${l.protocol} ${l.address} ${l.port} ${l.process}`} filter={t('filter')} sort={{ key: 'port', down: false }} />{/snippet}
</Load>
