<script lang="ts">
  import { createInfiniteQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { bytes, dateTime } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import { takenAt, type Place, type Snapshot } from './backup.ts';

  const t = messages('backups.browse', {
    title: 'Files from {time}', help: 'Choose a file or folder. It goes into a copy folder of the site’s files, so nothing live changes.', root: 'Site files', path: 'Folder',
    restore: 'Restore', restoreOf: 'Restore {name}', link: 'Link', empty: 'This folder is empty.', more: 'Show more', reading: 'Reading the backup. This can take a moment.', close: 'Close',
    confirmTitle: 'Restore “{name}”?', confirmBody: 'It is put into a copy folder of the site’s files. The panel removes that folder after 7 days.', confirm: 'Restore into copy',
  });
  let { siteId, place, snapshot, onclose }: { siteId: number; place: Place; snapshot: Snapshot; onclose: () => void } = $props();
  let folder = $state('.');
  type Entry = Schemas['BackupEntry'];
  const query = createInfiniteQuery(() => ({
    queryKey: keys.sites.sub(siteId, 'backup-files', place, snapshot.id, folder),
    queryFn: ({ pageParam }) => ok(api.GET('/sites/{site_id}/backups/files', { params: { path: { site_id: siteId }, query: { snapshot: snapshot.id, path: folder, offset: pageParam, place } } })),
    initialPageParam: 0,
    getNextPageParam: (last) => last.next || undefined,
    staleTime: 5 * 60_000,
  }));
  /** Folders first, within what is read so far. */
  const entries = $derived((query.data?.pages.flatMap((page) => page.entries) ?? []).toSorted((a, b) => Number(b.dir) - Number(a.dir) || a.name.localeCompare(b.name)));
  const pathOf = (name: string) => (folder === '.' ? name : `${folder}/${name}`);
  const trail = $derived(folder === '.' ? [] : folder.split('/').map((name, i, all) => ({ name, path: all.slice(0, i + 1).join('/') })));

  async function restore(entry: Entry) {
    if (!(await confirmAction({ title: t('confirmTitle', { name: entry.name }), body: t('confirmBody'), action: t('confirm') }))) return;
    const done = await attempt(() => startJob(ok(api.POST('/sites/{site_id}/backups/restore', { params: { path: { site_id: siteId } }, body: { snapshot: snapshot.id, place, in_place: false, path: pathOf(entry.name) } })), { log: true }));
    if (done) onclose();
  }
</script>

<Dialog title={t('title', { time: dateTime(takenAt(snapshot)) })} size="lg" {onclose}>
  <div class="grid gap-3">
    <p class="text-[13px] text-muted">{t('help')}</p>
    <nav aria-label={t('path')}>
      <ol class="flex flex-wrap items-center text-[13px]">
        <li><button type="button" class="link px-1.5 py-0.5" aria-current={folder === '.' ? 'location' : undefined} onclick={() => (folder = '.')}>{t('root')}</button></li>
        {#each trail as step (step.path)}
          <li class="flex items-center"><Icon name="chevron-right" class="size-3.5 text-subtle" /><button type="button" class="link px-1.5 py-0.5 break-all" aria-current={step.path === folder ? 'location' : undefined} onclick={() => (folder = step.path)}>{step.name}</button></li>
        {/each}
      </ol>
    </nav>
    {#if query.isPending}
      <p class="text-[13px] text-muted" role="status">{t('reading')}</p><Skeleton rows={4} />
    {:else if query.isError}
      <ErrorState error={query.error} retry={() => query.refetch()} />
    {:else}
      {#if entries.length === 0}<p class="text-[13px] text-muted">{t('empty')}</p>{/if}
      <ul class="max-h-[50dvh] divide-y divide-border overflow-y-auto">
        {#each entries as entry (entry.name)}
          <li class="flex items-center gap-2 py-1.5 text-[13px]">
            <Icon name={entry.dir ? 'folder' : 'file'} class="text-muted" />
            <span class="min-w-0 flex-1 break-all">
              {#if entry.dir}<button type="button" class="link text-start" onclick={() => (folder = pathOf(entry.name))}>{entry.name}</button>{:else}{entry.name}{/if}
              <span class="block text-xs text-subtle">{entry.link ? t('link') : entry.dir ? '' : bytes(entry.size)}</span>
            </span>
            {#if !entry.link && allowed('restoreBackup')}<button type="button" class="btn btn-sm" aria-label={t('restoreOf', { name: entry.name })} onclick={() => void restore(entry)}>{t('restore')}</button>{/if}
          </li>
        {/each}
      </ul>
      {#if query.hasNextPage}<button type="button" class="btn btn-sm justify-self-start" disabled={query.isFetchingNextPage} onclick={() => void query.fetchNextPage()}>{t('more')}</button>{/if}
    {/if}
  </div>
  {#snippet footer()}<button type="button" class="btn" onclick={onclose}>{t('close')}</button>{/snippet}
</Dialog>
