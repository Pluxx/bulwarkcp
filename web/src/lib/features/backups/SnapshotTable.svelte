<script lang="ts">
  import { bytes, dateTime } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { confirmIdentity } from '#lib/reauth.svelte.ts';
  import { allowed, identityConfirmed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import State from '#lib/ui/State.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { takenAt, zipUrl, type Place, type Snapshot } from './backup.ts';

  const t = messages('backups.snapshots', {
    label: 'Backups', taken: 'Taken', size: 'Size', id: 'Snapshot', checked: 'Tested', unverified: 'Not verified', actions: 'Actions', restore: 'Restore', restoreOf: 'Restore the backup from {time}', format: 'Format', zip: 'ZIP', snapshots: 'Snapshot', encrypted: 'Encrypted', open: 'Not encrypted', downloadOf: 'Download the ZIP from {time}', none: 'No backups yet', noneText: 'The first one is made at the time of the schedule, or now if you start it.',
  });
  let { siteId, place, snapshots, onrestore }: { siteId: number; place: Place; snapshots: Snapshot[]; onrestore: (snapshot: Snapshot) => void } = $props();
  const columns = $derived<Column<Snapshot>[]>([
    { key: 'taken', label: t('taken'), value: takenAt, cell: taken },
    { key: 'size', label: t('size'), value: (s) => s.size, cell: size, num: true },
    { key: 'format', label: t('format'), value: (s) => t(s.format), cell: format },
    { key: 'checked', label: t('checked'), cell: checked, from: 'md' },
    { key: 'id', label: t('id'), cell: id, from: 'lg' },
    ...(allowed('restoreBackup') || allowed('downloadBackup') ? [{ key: 'actions', label: t('actions'), quiet: true, num: true, cell: actions }] : []),
  ]);

  /** A link can't ask who is there, so that happens before the browser follows it. */
  async function download(event: MouseEvent & { currentTarget: HTMLAnchorElement }) {
    if (identityConfirmed()) return;
    event.preventDefault();
    const link = event.currentTarget;
    if (await confirmIdentity()) link.click();
  }
</script>

{#snippet taken(snapshot: Snapshot)}<span class="block">{dateTime(takenAt(snapshot))}</span><span class="text-xs text-muted"><Time at={takenAt(snapshot)} /></span>{/snippet}
{#snippet size(snapshot: Snapshot)}{bytes(snapshot.size)}{/snippet}
{#snippet format(snapshot: Snapshot)}<span class="block">{t(snapshot.format)}</span><span class="flex items-center gap-1 text-xs {snapshot.encrypted ? 'text-muted' : 'text-warning'}"><Icon name={snapshot.encrypted ? 'lock' : 'triangle-alert'} class="size-3.5" />{snapshot.encrypted ? t('encrypted') : t('open')}</span>{/snippet}
{#snippet checked()}<State state="unknown" label={t('unverified')} />{/snippet}
{#snippet id(snapshot: Snapshot)}<span class="font-mono text-xs">{snapshot.id.slice(0, 8)}</span>{/snippet}
{#snippet actions(snapshot: Snapshot)}
  {const time = $derived(dateTime(takenAt(snapshot)))}
  <span class="inline-flex justify-end gap-2">
    {#if snapshot.download && allowed('downloadBackup')}<a class="btn btn-sm btn-icon" href={zipUrl(siteId, snapshot, place)} download={snapshot.file ?? ''} onclick={download} aria-label={t('downloadOf', { time })} title={t('downloadOf', { time })}><Icon name="download" /></a>{/if}
    {#if allowed('restoreBackup')}<button type="button" class="btn btn-sm" aria-label={t('restoreOf', { time })} onclick={() => onrestore(snapshot)}>{t('restore')}</button>{/if}
  </span>
{/snippet}

<Table label={t('label')} rows={snapshots} {columns} key={(s) => s.id} sort={{ key: 'taken', down: true }}>
  {#snippet empty()}<EmptyState icon="archive" title={t('none')} text={t('noneText')} />{/snippet}
</Table>
