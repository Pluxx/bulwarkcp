<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { takenAt } from '#lib/features/backups/backup.ts';
  import { placeWords, snapshotWords } from '#lib/features/backups/words.ts';
  import { bytes, dateTime } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { stackBackupsOptions, type StackBackup } from './stack.ts';

  const t = messages('docker.snapshots', { reason: 'Made', planned: 'By the schedule or by hand', restore: 'Before a restore', module: 'Before an update or another change', unknown: 'Unknown' });
  let { stackId, onrestore }: { stackId: number; onrestore: (backup: StackBackup) => void } = $props();
  const query = createQuery(() => stackBackupsOptions(stackId));
  const columns: Column<StackBackup>[] = [
    { key: 'taken', label: snapshotWords('taken'), value: takenAt, cell: taken },
    { key: 'reason', label: t('reason'), value: ({ reason }) => t(reason), from: 'sm' },
    { key: 'size', label: snapshotWords('size'), value: ({ size }) => size, cell: size, num: true },
    { key: 'id', label: snapshotWords('id'), cell: id, from: 'lg' },
    ...(allowed('restoreStackBackup') ? [{ key: 'actions', label: snapshotWords('actions'), quiet: true, num: true, cell: actions }] : []),
  ];
</script>

{#snippet taken(backup: StackBackup)}<span class="block">{dateTime(takenAt(backup))}</span><span class="text-xs text-muted"><Time at={takenAt(backup)} /></span>{/snippet}
{#snippet size(backup: StackBackup)}{backup.size ? bytes(backup.size) : t('unknown')}{/snippet}
{#snippet id(backup: StackBackup)}<span class="font-mono text-xs">{backup.id.slice(0, 8)}</span>{/snippet}
{#snippet actions(backup: StackBackup)}<button type="button" class="btn btn-sm" aria-label={snapshotWords('restoreOf', { time: dateTime(takenAt(backup)) })} onclick={() => onrestore(backup)}>{snapshotWords('restore')}</button>{/snippet}

{#if query.isPending}<p class="text-[13px] text-muted" role="status">{placeWords('reading')}</p>{/if}
<Load {query}>
  {#snippet children(backups)}
    <Table label={snapshotWords('label')} rows={backups} {columns} key={(backup) => backup.id} nameOf={(backup) => dateTime(takenAt(backup))} sort={{ key: 'taken', down: true }}>
      {#snippet empty()}<EmptyState icon="archive" title={snapshotWords('none')} text={snapshotWords('noneText')} />{/snippet}
    </Table>
  {/snippet}
</Load>
