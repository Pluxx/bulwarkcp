<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { bytes, dateTime } from '#lib/format.ts';
  import { confirmIdentity } from '#lib/reauth.svelte.ts';
  import { allowed, identityConfirmed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import State from '#lib/ui/State.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Menu, { type MenuItem } from '#lib/ui/Menu.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { run } from '../sites/actions.ts';
  import { takenAt, zipUrl, type Place, type Snapshot } from './backup.ts';
  import BackupNote from './BackupNote.svelte';
  import BrowseBackup from './BrowseBackup.svelte';
  import { snapshotWords as t } from './words.ts';

  let { siteId, place, snapshots, onrestore }: { siteId: number; place: Place; snapshots: Snapshot[]; onrestore: (snapshot: Snapshot) => void } = $props();
  const columns = $derived<Column<Snapshot>[]>([
    { key: 'taken', label: t('taken'), value: takenAt, cell: taken },
    { key: 'size', label: t('size'), value: (s) => s.size, cell: size, num: true, from: 'sm' },
    { key: 'format', label: t('format'), value: (s) => t(s.format), cell: format },
    { key: 'checked', label: t('checked'), cell: checked, from: 'md' },
    { key: 'id', label: t('id'), cell: id, from: 'lg' },
    ...(allowed('restoreBackup') || allowed('downloadBackup') || allowed('browseBackup') || allowed('setBackupKeep') ? [{ key: 'actions', label: t('actions'), quiet: true, num: true, cell: actions }] : []),
  ]);

  let noting = $state.raw<Snapshot>();
  let browsing = $state.raw<Snapshot>();
  const kept = $derived(snapshots.filter((snapshot) => snapshot.kept).length);

  async function keep(snapshot: Snapshot, on: boolean) {
    if (!on && !(await confirmAction({ title: t('releaseTitle'), body: t('releaseBody'), action: t('release'), danger: true }))) return;
    await run(ok(api.POST('/sites/{site_id}/backups/keep', { params: { path: { site_id: siteId } }, body: { id: snapshot.id, place, keep: on } })));
  }
  const items = (snapshot: Snapshot): MenuItem[] => [
    ...(snapshot.format === 'snapshots' && allowed('browseBackup') ? [{ label: t('browse'), icon: 'folder' as const, run: () => (browsing = snapshot) }] : []),
    ...(allowed('setBackupNote') ? [{ label: t('note'), icon: 'pencil' as const, run: () => (noting = snapshot) }] : []),
    ...(allowed('setBackupKeep') ? [{ label: snapshot.kept ? t('release') : t('keep'), icon: 'lock' as const, run: () => void keep(snapshot, !snapshot.kept) }] : []),
  ];

  /** A link can't ask who is there, so that happens before the browser follows it. */
  async function download(event: MouseEvent & { currentTarget: HTMLAnchorElement }) {
    if (identityConfirmed()) return;
    event.preventDefault();
    const link = event.currentTarget;
    if (await confirmIdentity()) link.click();
  }
</script>

{#snippet taken(snapshot: Snapshot)}
  <span class="block">{dateTime(takenAt(snapshot))}</span><span class="text-xs text-muted"><Time at={takenAt(snapshot)} /></span>
  {#if snapshot.kept}<span class="ms-2 inline-flex items-center gap-1 text-xs font-medium"><Icon name="lock" class="size-3.5" />{t('kept')}</span>{/if}
  {#if snapshot.note}<span class="block text-xs break-words whitespace-normal">{snapshot.note}</span>{/if}
{/snippet}
{#snippet size(snapshot: Snapshot)}{bytes(snapshot.size)}{/snippet}
{#snippet format(snapshot: Snapshot)}<span class="block">{t(snapshot.format)}</span><span class="flex items-center gap-1 text-xs {snapshot.encrypted ? 'text-muted' : 'text-warning'}"><Icon name={snapshot.encrypted ? 'lock' : 'triangle-alert'} class="size-3.5" />{snapshot.encrypted ? t('encrypted') : t('open')}</span>{/snippet}
{#snippet checked()}<State state="unknown" label={t('unverified')} />{/snippet}
{#snippet id(snapshot: Snapshot)}<span class="font-mono text-xs">{snapshot.id.slice(0, 8)}</span>{/snippet}
{#snippet actions(snapshot: Snapshot)}
  {const time = $derived(dateTime(takenAt(snapshot)))}
  <span class="inline-flex justify-end gap-2">
    {#if snapshot.download && allowed('downloadBackup')}<a class="btn btn-sm btn-icon" href={zipUrl(siteId, snapshot, place)} download={snapshot.file ?? ''} onclick={download} aria-label={t('downloadOf', { time })}><Icon name="download" /></a>{/if}
    {#if allowed('restoreBackup')}<button type="button" class="btn btn-sm" aria-label={t('restoreOf', { time })} onclick={() => onrestore(snapshot)}>{t('restore')}</button>{/if}
    {#if items(snapshot).length}<Menu label={t('more', { time })} items={items(snapshot)} />{/if}
  </span>
{/snippet}

{#if kept}<p class="mb-2 text-xs text-muted">{t('keptCount', { count: kept })}</p>{/if}
<Table label={t('label')} rows={snapshots} {columns} key={(s) => s.id} nameOf={(s) => dateTime(takenAt(s))} sort={{ key: 'taken', down: true }}>
  {#snippet empty()}<EmptyState icon="archive" title={t('none')} text={t('noneText')} />{/snippet}
</Table>

{#if noting}<BackupNote {siteId} {place} snapshot={noting} onclose={() => (noting = undefined)} />{/if}
{#if browsing}<BrowseBackup {siteId} {place} snapshot={browsing} onclose={() => (browsing = undefined)} />{/if}
