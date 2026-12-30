<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { onEvent } from '#lib/events/index.svelte.ts';
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { isOver } from '#lib/jobs.svelte.ts';
  import { queryClient } from '#lib/query.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { run } from '../actions.ts';
  import { fileSource } from './source.ts';
  import { shortList } from './paths.ts';
  import Failures, { failuresOf, type Failure } from './Failures.svelte';

  const t = messages('sites.trashedFiles', {
    title: 'Deleted files', intro: 'Files deleted here stay for 7 days. Files deleted over SFTP or by the site are gone at once.',
    projectsIntro: 'Files deleted here stay for 7 days. Files deleted in a console are gone at once.',
    label: 'Trash', path: 'Where it was', deleted: 'Deleted', size: 'Size', actions: 'Actions', restore: 'Restore', restoreOf: 'Restore {name}', remove: 'Delete for good', removeOf: 'Delete for good: {name}',
    empty: 'Empty the trash', none: 'The trash is empty', noneText: 'Deleted files appear here.', more: 'Only the newest entries are shown.', close: 'Close',
    emptyTitle: 'Empty the trash?', emptyBody: 'Everything in the trash is deleted for good.', foreverOne: 'Delete “{name}” for good?', foreverMany: 'Delete {count} entries for good?', foreverNames: 'Deleted now and cannot be brought back: {names}',
    tooMany: 'Choose at most 200 at once.',
  });
  let { onclose, onrestored }: { onclose: () => void; onrestored: () => void } = $props();
  const source = fileSource();
  const queryKey = source.key('trash');
  const query = createQuery(() => ({ queryKey, queryFn: source.trash, staleTime: 0 }));
  const reload = () => queryClient.invalidateQueries({ queryKey });
  $effect(() => onEvent('job', ({ data }) => source.ownsJob(data.site_id) && data.kind === 'file.trash_empty' && isOver(data.state) && void reload()));

  type Trashed = Schemas['TrashedFile'];
  let chosen = $state<(string | number)[]>([]);
  let failures = $state.raw<Failure[]>([]);
  const entries = $derived(query.data?.entries ?? []);
  const picked = $derived(entries.filter((entry) => chosen.includes(entry.id)).map((entry) => entry.id));
  const pathOf = (entryId: string) => entries.find((entry) => entry.id === entryId)?.path ?? entryId;

  const restore = (ids: string[]) => attempt(async () => {
    const { results } = await source.restore({ ids });
    failures = failuresOf(results).map(({ name, error }) => ({ name: pathOf(name), error }));
    chosen = [];
    onrestored();
    await reload();
  });
  async function remove(ids: string[]) {
    const paths = ids.map(pathOf);
    if (!(await confirmAction({ title: paths.length === 1 ? t('foreverOne', { name: paths[0]! }) : t('foreverMany', { count: paths.length }), body: t('foreverNames', { names: shortList(paths) }), action: t('remove'), danger: true }))) return;
    await attempt(async () => {
      await source.deleteTrash({ ids });
      chosen = [];
      await reload();
    });
  }
  async function emptyAll() {
    if (!(await confirmAction({ title: t('emptyTitle'), body: t('emptyBody'), action: t('empty'), danger: true }))) return;
    await run(source.emptyTrash());
    chosen = [];
  }

  const columns: Column<Trashed>[] = [
    { key: 'path', label: t('path'), value: (e) => e.path, cell: path },
    { key: 'deleted', label: t('deleted'), value: (e) => e.deleted, cell: deleted, from: 'sm' },
    { key: 'size', label: t('size'), value: (e) => (e.dir ? null : e.size), cell: size, num: true, from: 'md' },
    { key: 'actions', label: t('actions'), quiet: true, num: true, cell: actions },
  ];
</script>

{#snippet path(entry: Trashed)}<span class="break-all">{entry.path}{entry.dir ? '/' : ''}</span>{/snippet}
{#snippet deleted(entry: Trashed)}<Time at={entry.deleted} />{/snippet}
{#snippet size(entry: Trashed)}{entry.dir ? '' : bytes(entry.size)}{/snippet}
{#snippet actions(entry: Trashed)}
  <span class="inline-flex flex-wrap justify-end gap-2">
    <button type="button" class="btn btn-sm" aria-label={t('restoreOf', { name: entry.path })} onclick={() => void restore([entry.id])}>{t('restore')}</button>
    <button type="button" class="btn btn-sm" aria-label={t('removeOf', { name: entry.path })} onclick={() => void remove([entry.id])}>{t('remove')}</button>
  </span>
{/snippet}
{#snippet toolbar()}
  {#if picked.length > 200}<span class="text-xs text-warning">{t('tooMany')}</span>{/if}
  {#if picked.length}
    <button type="button" class="btn btn-sm" disabled={picked.length > 200} onclick={() => void restore(picked)}>{t('restore')}</button>
    <button type="button" class="btn btn-sm" disabled={picked.length > 200} onclick={() => void remove(picked)}>{t('remove')}</button>
  {/if}
  {#if entries.length}<button type="button" class="btn btn-sm btn-danger" onclick={() => void emptyAll()}>{t('empty')}</button>{/if}
{/snippet}

<Dialog title={t('title')} size="lg" {onclose}>
  <div class="grid gap-3">
    <p class="text-[13px] text-muted">{t(source.kind === 'site' ? 'intro' : 'projectsIntro')}</p>
    <Failures {failures} />
    <Load {query} rows={4}>
      {#snippet children(data)}
        {#if data.truncated}<Notice type="info">{t('more')}</Notice>{/if}
        <Table label={t('label')} rows={data.entries} {columns} key={(e) => e.id} nameOf={(e) => e.path} bind:chosen {toolbar}>
          {#snippet empty()}<EmptyState icon="trash" title={t('none')} text={t('noneText')} />{/snippet}
        </Table>
      {/snippet}
    </Load>
  </div>
  {#snippet footer()}<button type="button" class="btn" onclick={onclose}>{t('close')}</button>{/snippet}
</Dialog>
