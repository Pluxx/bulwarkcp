<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { takenAt, type Snapshot } from '#lib/features/backups/backup.ts';
  import { placeWords, snapshotWords } from '#lib/features/backups/words.ts';
  import { bytes, dateTime } from '#lib/format.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { panelSnapshotsOptions } from './queries.ts';

  const query = createQuery(panelSnapshotsOptions);
  const columns: Column<Snapshot>[] = [
    { key: 'taken', label: snapshotWords('taken'), value: takenAt, cell: taken },
    { key: 'size', label: snapshotWords('size'), value: ({ size }) => size, cell: size, num: true },
    { key: 'id', label: snapshotWords('id'), cell: id, from: 'sm' },
  ];
</script>

{#snippet taken(snapshot: Snapshot)}<span class="block">{dateTime(takenAt(snapshot))}</span><span class="text-xs text-muted"><Time at={takenAt(snapshot)} /></span>{/snippet}
{#snippet size(snapshot: Snapshot)}{snapshot.size ? bytes(snapshot.size) : '–'}{/snippet}
{#snippet id(snapshot: Snapshot)}<span class="font-mono text-xs">{snapshot.id.slice(0, 8)}</span>{/snippet}

{#if query.isPending}<p class="text-[13px] text-muted" role="status">{placeWords('reading')}</p>{/if}
<Load {query}>
  {#snippet children(snapshots)}
    <Table label={snapshotWords('label')} rows={snapshots} {columns} key={(snapshot) => snapshot.id} nameOf={(snapshot) => dateTime(takenAt(snapshot))} sort={{ key: 'taken', down: true }}>
      {#snippet empty()}<EmptyState icon="archive" title={snapshotWords('none')} text={snapshotWords('noneText')} />{/snippet}
    </Table>
  {/snippet}
</Load>
