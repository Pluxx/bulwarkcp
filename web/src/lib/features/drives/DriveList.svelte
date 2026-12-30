<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { messages } from '#lib/i18n/index.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import State from '#lib/ui/State.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import ConnectDrive from './ConnectDrive.svelte';
  import { disconnect } from './disconnect.ts';
  import { drivesOptions, MICROSOFT_ACCESS, serviceOf, type Drive } from './drives.ts';

  const t = messages('drives.list', {
    label: 'Your cloud drives', intro: 'The file manager opens them in a panel of its own and copies files into sites and workspaces. The access is read-only, and a drive that nobody uses for 90 days is disconnected.', name: 'Name', service: 'Service', state: 'State', used: 'Last used', actions: 'Actions',
    connected: 'Connected', ended: 'Access ended', connect: 'Connect a drive', again: 'Connect again', againOf: 'Connect again: {name}', remove: 'Disconnect {name}', none: 'No drives connected', noneText: 'Connect Google Drive or OneDrive to copy files from there.',
    microsoft: 'Microsoft goes on listing the app until you remove it there.', microsoftLink: 'Apps with access to your account', newTab: '(opens in a new tab)',
  });
  const query = createQuery(drivesOptions);
  let connecting = $state.raw<{ again?: Drive }>();
  /** A OneDrive was just disconnected: the rest is up to the person. */
  let leftover = $state(false);

  async function remove(drive: Drive) {
    if (await disconnect(drive, { name: drive.name })) leftover ||= drive.kind === 'onedrive';
  }
  const columns: Column<Drive>[] = [
    { key: 'name', label: t('name'), value: (x) => x.name, cell: name },
    { key: 'service', label: t('service'), value: (x) => serviceOf(x.kind), from: 'sm' },
    { key: 'state', label: t('state'), value: (x) => x.signed_out, cell: status },
    { key: 'used', label: t('used'), value: (x) => x.used_at, cell: used, from: 'md' },
    { key: 'actions', label: t('actions'), quiet: true, cell: actions, num: true },
  ];
</script>

{#snippet name(drive: Drive)}<span class="[overflow-wrap:anywhere]">{drive.name}{#if drive.account}<span class="block text-xs text-muted">{drive.account}</span>{/if}</span>{/snippet}
{#snippet status(drive: Drive)}
  <span class="flex flex-wrap items-center gap-2"><State state={drive.signed_out ? 'failed' : 'ok'} label={drive.signed_out ? t('ended') : t('connected')} />
  {#if drive.signed_out}<button type="button" class="btn btn-sm" aria-label={t('againOf', { name: drive.name })} onclick={() => (connecting = { again: drive })}><Icon name="refresh" />{t('again')}</button>{/if}</span>
{/snippet}
{#snippet used(drive: Drive)}<Time at={drive.used_at} />{/snippet}
{#snippet actions(drive: Drive)}<button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('remove', { name: drive.name })} onclick={() => void remove(drive)}><Icon name="trash" /></button>{/snippet}

<p class="max-w-prose text-[13px] text-muted">{t('intro')}</p>
{#if leftover}<Notice>{t('microsoft')} <a class="link inline-flex items-center gap-1" href={MICROSOFT_ACCESS} target="_blank" rel="noopener noreferrer">{t('microsoftLink')}<Icon name="external-link" class="size-3.5" /><span class="sr-only">{t('newTab')}</span></a></Notice>{/if}
<Load {query} rows={3}>
  {#snippet children(rows)}
    <Table label={t('label')} {rows} {columns} key={(x) => x.id} nameOf={(x) => x.name}>
      {#snippet toolbar()}<button type="button" class="btn btn-sm btn-primary" onclick={() => (connecting = {})}><Icon name="plus" />{t('connect')}</button>{/snippet}
      {#snippet empty()}<EmptyState icon="cloud" title={t('none')} text={t('noneText')} />{/snippet}
    </Table>
  {/snippet}
</Load>
{#if connecting}<ConnectDrive again={connecting.again} onclose={() => (connecting = undefined)} />{/if}
