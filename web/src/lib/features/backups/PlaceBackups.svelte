<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { messages } from '#lib/i18n/index.ts';
  import Load from '#lib/ui/Load.svelte';
  import { snapshotsOptions, type Place, type Snapshot } from './backup.ts';
  import SnapshotTable from './SnapshotTable.svelte';

  const t = messages('backups.place', { reading: 'Reading the list from the target. This can take a moment.' });
  /** The backups at one of the two targets. It is read only once somebody looks at it. */
  let { siteId, place, onrestore }: { siteId: number; place: Place; onrestore: (snapshot: Snapshot, place: Place) => void } = $props();
  const query = createQuery(() => snapshotsOptions(siteId, place));
</script>

{#if query.isPending}<p class="text-[13px] text-muted" role="status">{t('reading')}</p>{/if}
<Load {query}>{#snippet children(snapshots)}<SnapshotTable {siteId} {place} {snapshots} onrestore={(snapshot) => onrestore(snapshot, place)} />{/snippet}</Load>
