<script lang="ts">
  import { createQuery, keepPreviousData } from '@tanstack/svelte-query';
  import { tick } from 'svelte';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { ApiError } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { queryClient } from '#lib/query.ts';
  import { errorText, toast, toastError } from '#lib/toast.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Menu, { type MenuItem } from '#lib/ui/Menu.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { allowed } from '#lib/session.svelte.ts';
  import { run } from '../actions.ts';
  import CompareDialog from './CompareDialog.svelte';
  import EntryDialog from './EntryDialog.svelte';
  import Failures, { failuresOf, type Failure } from './Failures.svelte';
  import MoveDialog from './MoveDialog.svelte';
  import TrashDialog from './TrashDialog.svelte';
  import { droppedTree, leaves, MAX_FILES, pickedTree, TooMany, type Tree } from './tree.ts';
  import FetchDialog from './FetchDialog.svelte';
  import FileSearch from './FileSearch.svelte';
  import { folderKey, folderOptions, readAhead } from './folders.ts';
  import { editable, isZip, join, nameOf, originOf, parentOf, ROOT, shortList, trailOf, viewable, type Entry } from './paths.ts';
  import { letters, octal, presetOf, tooOpen } from './permissions.ts';
  import PermissionsDialog from './PermissionsDialog.svelte';
  import { fileSource } from './source.ts';
  import type { Uploads } from './uploads.svelte.ts';
  import { tip } from '#lib/ui/tip.ts';

  const t = messages('sites.fileManager', {
    label: 'Files', path: 'Folder', root: 'Site files', name: 'Name', size: 'Size', modified: 'Changed', access: 'Access', actions: 'Actions', filter: 'Filter this folder', upload: 'Upload', fromUrl: 'From a URL', newItem: 'New', drive: 'Cloud drive', dropDrive: 'Drop to copy to this folder', folder: 'New folder', file: 'New file', search: 'Find text', more: 'Actions for {name}',
    edit: 'Edit', view: 'View', open: 'Open', download: 'Download', rename: 'Rename or move', permissions: 'Change access', zip: 'Pack into a zip', unzip: 'Unpack', remove: 'Delete',
    normal: 'Normal', private: 'Private', readonly: 'Read only', executable: 'Executable', tooOpen: 'Everyone may change it', link: 'Link',
    empty: 'This folder is empty', emptyText: 'Upload files or drop them here.', drop: 'Drop the files to upload them to this folder', truncated: 'This folder has more entries than can be shown. Use “Find text” or SFTP for the rest.',
    gone: 'This folder does not exist', goneText: 'It was moved or deleted.', toRoot: 'Open the site files', projects: 'Projects', toProjects: 'Open the projects',
    putBack: 'Put back', putBackTitle: 'Replace “{path}”?', putBackBody: 'The site has something there already. It is replaced by the one from the backup and cannot be brought back.', putBackDone: '“{path}” is back in its place', putBackNoFolder: 'The folder “{folder}” no longer exists in the site. Create it first, or put the whole folder back.', openFolder: 'Open folder',
    removeTitle: 'Delete “{name}”?', removeFile: 'The file goes to the trash and can be restored for 7 days.', removeFolder: 'The folder and everything in it go to the trash and can be restored for 7 days.', removed: '“{name}” moved to the trash',
    removeManyTitle: 'Delete {count} entries?', removeManyBody: 'They go to the trash and can be restored for 7 days.', removedMany: '{count} entries moved to the trash', forever: 'Delete for good', foreverOne: 'Delete “{name}” for good?', foreverMany: 'Delete {count} entries for good?', foreverNames: 'Deleted now and cannot be brought back: {names}', deletedForever: 'One entry deleted|{count} entries deleted', trash: 'Trash', notTrashed: 'Some entries could not go to the trash, for example because the disk is full.', deleteAnyway: 'Delete them for good',
    chosen: 'One entry chosen|{count} entries chosen', tooMany: 'Choose at most 200 at once.', compare: 'Compare', move: 'Move', pack: 'Pack into a zip', clear: 'Choose none', moved: 'One entry moved|{count} entries moved', uploadFolder: 'Upload folder', skipped: 'One name is not allowed and was left out: {names}|{count} names are not allowed and were left out, such as {names}', tooLarge: 'A folder may have at most {count} files and folders. Upload it as a zip instead.', noFolder: 'The folder {name} could not be created: {reason}',
    replaceTitle: 'Replace existing files?', replaceBody: 'one file with the same name exists in this folder and will be replaced: {names}|{count} files with the same names exist in this folder and will be replaced: {names}', replace: 'Replace', folderClash: 'A folder named “{name}” exists here, so this file was not uploaded.',
    keys: 'Keyboard: arrow keys move, Enter opens, Space chooses, Ctrl+A chooses all, Backspace goes up, F2 renames, Delete deletes, Shift+Delete deletes for good.',
  });
  /** The panel beside the list. `dragged` copies what is being dragged out of it. */
  type Side = { open: boolean; toggle: () => void; dragged: (() => void) | undefined };
  let { folder: wanted, uploads, side }: { folder: string; uploads: Uploads; side?: Side } = $props();
  const source = fileSource();
  const rootName = t(source.kind === 'site' ? 'root' : 'projects');
  // The old list stays until the next one is there, but nobody can act on it any more.
  const query = createQuery(() => ({ ...folderOptions(source, wanted), placeholderData: keepPreviousData }));
  const loading = $derived(query.isPlaceholderData);
  /** The folder of the list on screen. */
  const folder = $derived(query.data?.folder ?? wanted);
  const ahead = readAhead(source);
  const missing = $derived(query.error instanceof ApiError && query.error.status === 404);

  /** With the folder it was opened in: "Back" changes the list behind a dialog. */
  type Dialog = { folder: string } & ({ kind: 'folder' | 'file' | 'rename'; entry?: Entry; taken: string[] } | { kind: 'access'; entry: Entry });
  let dialog = $state.raw<Dialog>();
  const ask = (kind: 'folder' | 'file' | 'rename', entry?: Entry) => (dialog = { kind, folder, taken: query.data?.entries.map(({ name }) => name) ?? [], ...(entry && { entry }) });
  let viewing = $state.raw<{ entry: Entry; path: string }>();
  const view = (entry: Entry) => (viewing = { entry, path: join(folder, entry.name) });
  let searching = $state<string>();
  let fetching = $state.raw<{ folder: string; taken: string[] }>();
  let dragging = $state(false);
  let picker: HTMLInputElement;
  let folderPicker: HTMLInputElement;
  let table = $state<{ chooseAll: () => void }>();
  let chosen = $state<(string | number)[]>([]);
  let failures = $state.raw<Failure[]>([]);
  let moving = $state.raw<{ folder: string; names: string[] }>();
  let trash = $state(false);
  /** The names that are still there, in the order of the list. */
  /** Two text files that are chosen, the older one first. */
  const pair = $derived.by((): [string, string] | undefined => {
    const [a, b, more] = (query.data?.entries ?? []).filter((entry) => chosen.includes(entry.name)).toSorted((one, other) => one.modified - other.modified);
    return a && b && !more && editable(a) && editable(b) ? [a.name, b.name] : undefined;
  });
  let comparing = $state.raw<{ folder: string; names: [string, string] }>();
  const picked = $derived((query.data?.entries ?? []).filter((entry) => chosen.includes(entry.name)).map((entry) => entry.name));
  $effect(() => {
    void folder;
    chosen = [];
    failures = [];
  });
  let list = $state<HTMLElement>();

  const here = $derived(page.url.pathname);
  const folderUrl = (path: string) => (path === ROOT ? here : `${here}?path=${encodeURIComponent(path)}`);
  const editUrl = (path: string) => `${here}?edit=${encodeURIComponent(path)}`;
  const { rawUrl } = source;
  function download(path: string) {
    const link = document.createElement('a');
    link.href = rawUrl(path);
    link.download = nameOf(path);
    link.click();
  }
  const refresh = (path = folder) => queryClient.invalidateQueries({ queryKey: folderKey(source, path) });

  /** To the trash, or with `permanent` for good. */
  async function removeNames(names: string[], at: string, permanent: boolean): Promise<void> {
    await attempt(async () => {
      const { results } = await source.remove({ folder: at, names, permanent });
      const failed = failuresOf(results);
      const done = results.length - failed.length;
      failures = failed;
      chosen = chosen.filter((name) => failed.some((failure) => failure.name === name));
      if (done === 1 && !permanent) toast(t('removed', { name: results.find(({ error }) => !error)!.name }), { type: 'success' });
      else if (done) toast(t(permanent ? 'deletedForever' : 'removedMany', { count: done }), { type: 'success' });
      if (failed.length && !permanent) toast(t('notTrashed'), { type: 'warning', action: { label: t('deleteAnyway'), run: () => void remove(failed.map(({ name }) => name), at, true) } });
      await refresh(at);
    });
  }
  async function remove(names: string[], at: string, permanent: boolean) {
    const [name] = names;
    const entry = query.data?.entries.find((one) => one.name === name);
    const question = permanent
      ? { title: names.length === 1 ? t('foreverOne', { name: name! }) : t('foreverMany', { count: names.length }), body: t('foreverNames', { names: shortList(names) }), action: t('forever') }
      : names.length === 1
        ? { title: t('removeTitle', { name: name! }), body: t(entry?.dir && !entry.link ? 'removeFolder' : 'removeFile'), action: t('remove') }
        : { title: t('removeManyTitle', { count: names.length }), body: t('removeManyBody'), action: t('remove') };
    if (!(await confirmAction({ ...question, danger: true }))) return;
    const next = names.length === 1 ? neighbour(name!) : undefined;
    await removeNames(names, at, permanent);
    await tick();
    focusEntry(next);
  }
  function moved(results: Failure[], to: string) {
    failures = failuresOf(results);
    const done = results.length - failures.length;
    chosen = [];
    if (done) toast(t('moved', { count: done }), { type: 'success', fades: true, action: { label: t('openFolder'), run: () => void goto(folderUrl(to)) } });
    void refresh(to);
    void refresh(folder);
  }
  const pack = (names: string[]) => run(source.archive({ path: folder, names }));
  /** From an unpacked backup to where it was. */
  async function putBack(entry: Entry, to: string) {
    const from = join(folder, entry.name);
    const move = (overwrite: boolean) => source.rename({ from, to, overwrite });
    const isStatus = (error: unknown, code: number) => error instanceof ApiError && error.status === code;
    const next = neighbour(entry.name);
    try {
      try {
        await move(false);
      } catch (error) {
        if (!isStatus(error, 409)) throw error;
        if (!(await confirmAction({ title: t('putBackTitle', { path: to }), body: t('putBackBody'), action: t('replace'), danger: true }))) return;
        await move(true);
      }
      toast(t('putBackDone', { path: to }), { type: 'success', fades: true, action: { label: t('openFolder'), run: () => void goto(folderUrl(parentOf(to))) } });
      await Promise.all([refresh(parentOf(from)), refresh(parentOf(to))]);
      await tick();
      focusEntry(next);
    } catch (error) {
      if (isStatus(error, 404) && parentOf(to) !== ROOT) toast(t('putBackNoFolder', { folder: parentOf(to) }), { type: 'error' });
      else toastError(error);
    }
  }
  const body = (entry: Entry) => ({ path: join(folder, entry.name) });

  const items = (entry: Entry): MenuItem[] => {
    const origin = source.canPutBack ? originOf(join(folder, entry.name)) : undefined;
    return [
      ...(origin ? [{ label: t('putBack'), icon: 'rotate-ccw' as const, hint: origin, run: () => void putBack(entry, origin) }] : []),
      entry.dir ? { label: t('open'), icon: 'folder', href: folderUrl(join(folder, entry.name)) } : { label: t('edit'), icon: 'pencil', disabled: !editable(entry), run: () => void goto(editUrl(join(folder, entry.name))) },
      ...(viewable(entry) ? [{ label: t('view'), icon: 'eye' as const, run: () => view(entry) }] : []),
      ...(entry.dir ? [] : [{ label: t('download'), icon: 'download' as const, run: () => download(join(folder, entry.name)) }]),
      { label: t('rename'), icon: 'rename', hint: 'F2', run: () => ask('rename', entry), separated: true },
      ...(entry.link ? [] : [{ label: t('permissions'), icon: 'lock' as const, run: () => (dialog = { kind: 'access', folder, entry }) }]),
      ...(entry.link ? [] : [{ label: t('zip'), icon: 'file-zip' as const, run: () => void run(source.archive(body(entry))) }]),
      ...(isZip(entry) ? [{ label: t('unzip'), icon: 'unzip' as const, run: () => void run(source.extract(body(entry))) }] : []),
      { label: t('remove'), icon: 'trash', hint: 'Del', danger: true, run: () => void remove([entry.name], folder, false), separated: true },
      { label: t('forever'), icon: 'x', hint: 'Shift+Del', danger: true, run: () => void remove([entry.name], folder, true) },
    ];
  };

  async function upload(files: File[]) {
    const target = folder;
    const entries = new Map(query.data?.entries.map((entry) => [entry.name, entry]));
    const sendable = files.filter(({ name }) => {
      if (!entries.get(name)?.dir) return true;
      toast(t('folderClash', { name }), { type: 'warning' });
      return false;
    });
    const clashes = sendable.filter(({ name }) => entries.has(name)).map(({ name }) => name);
    if (clashes.length && !(await confirmAction({ title: t('replaceTitle'), body: t('replaceBody', { count: clashes.length, names: shortList(clashes) }), action: t('replace'), danger: true }))) return;
    if (sendable.length) uploads.add(sendable, target, clashes);
  }
  /** Creates the folders first, because an upload does not. */
  async function uploadTree(read: () => Tree | Promise<Tree>) {
    const target = folder;
    let tree: Tree;
    try {
      tree = await read();
    } catch (error) {
      if (error instanceof TooMany) return void toast(t('tooLarge', { count: MAX_FILES }), { type: 'error' });
      return toastError(error);
    }
    if (tree.skipped.length) toast(t('skipped', { count: tree.skipped.length, names: tree.skipped.slice(0, 3).join(', ') }), { type: 'warning' });
    const failed: Failure[] = [];
    for (const path of leaves(tree.folders)) {
      try {
        await source.makeFolder({ path: join(target, path) });
      } catch (error) {
        failed.push({ name: path, error: t('noFolder', { name: path, reason: errorText(error) ?? '' }) });
      }
    }
    failures = failed;
    if (tree.files.length) uploads.addTree(tree.files, target);
    await refresh(target);
  }
  function drop(event: DragEvent) {
    event.preventDefault();
    dragging = false;
    if (side?.dragged) return side.dragged();
    const dropped = [...(event.dataTransfer?.items ?? [])].filter(({ kind }) => kind === 'file');
    const entries = dropped.map((item) => item.webkitGetAsEntry?.() ?? undefined);
    if (entries.some((entry) => entry?.isDirectory)) return void uploadTree(() => droppedTree(entries.filter((entry) => entry !== undefined)));
    const files = dropped.flatMap((item) => item.getAsFile() ?? []);
    if (files.length) void upload(files);
  }

  // Keyboard: the links with data-entry are the rows.
  const links = () => [...(list?.querySelectorAll<HTMLElement>('[data-entry]') ?? [])];
  const focusEntry = (name?: string) => (links().find((link) => link.dataset.entry === name) ?? links()[0])?.focus();
  function neighbour(name: string): string | undefined {
    const all = links().map((link) => link.dataset.entry);
    const at = all.indexOf(name);
    return all[at + 1] ?? all[at - 1];
  }
  function onkeydown(event: KeyboardEvent) {
    const link = event.target as HTMLElement;
    const name = link.dataset?.entry;
    if (name === undefined || event.altKey) return;
    if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'a') {
      event.preventDefault();
      table?.chooseAll();
      return;
    }
    if (event.ctrlKey || event.metaKey) return;
    const all = links();
    const at = all.indexOf(link);
    const entry = query.data?.entries.find((one) => one.name === name);
    const act = {
      ArrowDown: () => all[at + 1]?.focus(),
      ArrowUp: () => all[at - 1]?.focus(),
      Backspace: () => folder !== ROOT && void openFolder(parentOf(folder), nameOf(folder)),
      F2: () => entry && ask('rename', entry),
      Delete: () => entry && void remove(picked.includes(entry.name) ? picked : [entry.name], folder, event.shiftKey),
      ' ': () => (chosen = chosen.includes(name) ? chosen.filter((one) => one !== name) : [...chosen, name]),
    }[event.key];
    if (!act) return;
    event.preventDefault();
    act();
  }
  let focusNext: string | undefined;
  async function openFolder(path: string, focus?: string) {
    focusNext = focus;
    await goto(folderUrl(path));
  }
  // A folder opened from the list keeps the keyboard in the list.
  $effect(() => {
    if (!query.data || loading || focusNext === undefined) return;
    const name = focusNext;
    focusNext = undefined;
    void tick().then(() => focusEntry(name));
  });

  /** Beside the panel the row has half the room: signs instead of words, and the rare actions in a menu. */
  const narrow = $derived(side?.open ?? false);
  const mayFetch = $derived(Boolean(source.fetch) && allowed('fetchFile'));
  const fetchHere = () => (fetching = { folder, taken: query.data?.entries.map(({ name }) => name) ?? [] });
  const more = $derived<MenuItem[]>([
    ...(mayFetch ? [{ label: t('fromUrl'), icon: 'link' as const, disabled: !query.data || loading, run: fetchHere, separated: true }] : []),
    { label: t('uploadFolder'), icon: 'upload', disabled: !query.data || loading, run: () => folderPicker.click(), separated: !mayFetch },
  ]);

  const accessOf = (entry: Entry) => {
    const preset = presetOf(entry.mode, entry.dir);
    return entry.link ? t('link') : preset ? t(preset) : letters(entry.mode);
  };
  const columns = $derived<Column<Entry>[]>([
    // The space sorts folders before files.
    { key: 'name', label: t('name'), value: (entry) => (entry.dir ? ' ' : '') + entry.name, cell: name },
    { key: 'size', label: t('size'), value: (entry) => (entry.dir ? null : entry.size), cell: size, num: true, from: 'sm' },
    { key: 'modified', label: t('modified'), value: (entry) => entry.modified, cell: modified, from: side?.open ? 'xl' : 'md' },
    // Next to the panel there is no room for it.
    ...(side?.open ? [] : [{ key: 'access', label: t('access'), value: accessOf, cell: access, from: 'lg' as const }]),
    { key: 'actions', label: t('actions'), quiet: true, cell: actions, num: true },
  ]);
</script>

{#snippet name(entry: Entry)}
  {const path = $derived(join(folder, entry.name))}
  <span class="flex min-w-0 items-center gap-2">
    <Icon name={entry.dir ? 'folder' : isZip(entry) ? 'file-zip' : editable(entry) ? 'file-code' : 'file'} class={entry.dir ? 'text-fg' : 'text-subtle'} />
    {#if entry.dir}<a class="file font-medium" data-entry={entry.name} data-folder={path} href={folderUrl(path)} onclick={() => (focusNext = '')}>{entry.name}</a>
    {:else if editable(entry)}<a class="file" data-entry={entry.name} href={editUrl(path)}>{entry.name}</a>
    {:else if viewable(entry)}<button type="button" class="file text-start" data-entry={entry.name} onclick={() => view(entry)}>{entry.name}</button>
    {:else}<a class="file" data-entry={entry.name} href={rawUrl(path)} download={entry.name}>{entry.name}</a>{/if}
  </span>
{/snippet}
{#snippet size(entry: Entry)}{entry.dir ? '' : bytes(entry.size)}{/snippet}
{#snippet modified(entry: Entry)}<Time at={entry.modified} />{/snippet}
{#snippet access(entry: Entry)}
  {const preset = $derived(presetOf(entry.mode, entry.dir))}
  <span class="inline-flex items-center gap-1 whitespace-nowrap {preset || entry.link ? 'text-muted' : 'font-mono text-xs'}" {...tip(octal(entry.mode))}>
    {#if !entry.link && tooOpen(entry.mode)}<Icon name="triangle-alert" class="size-3.5 text-warning" /><span class="sr-only">{t('tooOpen')}</span>{/if}{accessOf(entry)}
  </span>
{/snippet}
{#snippet actions(entry: Entry)}<Menu label={t('more', { name: entry.name })} items={items(entry)} />{/snippet}
{#snippet toolbar()}
  {#if picked.length}
    {const over = $derived(picked.length > 200)}
    <span class="text-xs text-muted" role="status">{over ? t('tooMany') : t('chosen', { count: picked.length })}</span>
    {#if pair}<button type="button" class="btn btn-sm {narrow ? 'btn-icon' : ''}" aria-label={narrow ? t('compare') : undefined} onclick={() => (comparing = { folder, names: pair })}><Icon name="file-code" />{narrow ? '' : t('compare')}</button>{/if}
    <button type="button" class="btn btn-sm {narrow ? 'btn-icon' : ''}" aria-label={narrow ? t('move') : undefined} disabled={over} onclick={() => (moving = { folder, names: picked })}><Icon name="move" />{narrow ? '' : t('move')}</button>
    <button type="button" class="btn btn-sm {narrow ? 'btn-icon' : ''}" aria-label={narrow ? t('pack') : undefined} disabled={over} onclick={() => void pack(picked)}><Icon name="file-zip" />{narrow ? '' : t('pack')}</button>
    <button type="button" class="btn btn-sm {narrow ? 'btn-icon' : ''}" aria-label={narrow ? t('remove') : undefined} disabled={over} onclick={() => void remove(picked, folder, false)}><Icon name="trash" />{narrow ? '' : t('remove')}</button>
    <button type="button" class="btn btn-sm {narrow ? 'btn-icon' : ''}" aria-label={narrow ? t('forever') : undefined} disabled={over} onclick={() => void remove(picked, folder, true)}><Icon name="x" />{narrow ? '' : t('forever')}</button>
    <button type="button" class="btn btn-ghost btn-sm" onclick={() => (chosen = [])}>{t('clear')}</button>
  {/if}
{/snippet}

<input class="hidden" type="file" multiple aria-label={t('upload')} tabindex="-1" bind:this={picker} onchange={() => { void upload([...(picker.files ?? [])]); picker.value = ''; }} />
<input class="hidden" type="file" webkitdirectory aria-label={t('uploadFolder')} tabindex="-1" bind:this={folderPicker} onchange={() => { const files = [...(folderPicker.files ?? [])]; folderPicker.value = ''; void uploadTree(() => pickedTree(files)); }} />

<div class="flex flex-wrap items-center gap-2 {narrow ? 'lg:flex-nowrap' : ''}">
  <nav class="me-auto min-w-0" aria-label={t('path')} {@attach ahead}>
    <ol class="flex flex-wrap items-center text-[13px]">
      <li class="flex items-center">{#if wanted === ROOT}<span class="px-1.5 font-semibold" aria-current="location">{rootName}</span>{:else}<a class="link px-1.5 py-0.5" data-folder={ROOT} href={here}>{rootName}</a>{/if}</li>
      {#each trailOf(wanted) as step (step.path)}
        <li class="flex min-w-0 items-center"><Icon name="chevron-right" class="size-3.5 text-subtle" />{#if step.path === wanted}<span class="px-1.5 font-semibold break-all" aria-current="location">{step.name}</span>{:else}<a class="link px-1.5 py-0.5 break-all" data-folder={step.path} href={folderUrl(step.path)}>{step.name}</a>{/if}</li>
      {/each}
    </ol>
  </nav>
  <button type="button" class="btn btn-sm {narrow ? 'btn-icon' : ''}" aria-label={narrow ? t('search') : undefined} disabled={loading} onclick={() => (searching = folder)}><Icon name="search" />{narrow ? '' : t('search')}</button>
  <Menu label={t('newItem')} class="btn btn-sm" items={[{ label: t('folder'), icon: 'folder', run: () => ask('folder') }, { label: t('file'), icon: 'file', run: () => ask('file') }, ...(narrow ? more : [])]}>
    {#snippet trigger()}<Icon name="plus" />{t('newItem')}<Icon name="chevron-down" />{/snippet}
  </Menu>
  {#if mayFetch && !narrow}<button type="button" class="btn btn-sm" disabled={!query.data || loading} onclick={fetchHere}><Icon name="link" />{t('fromUrl')}</button>{/if}
  {#if side}<button type="button" class="btn btn-sm {narrow ? 'btn-icon max-lg:hidden' : ''}" data-side aria-label={narrow ? t('drive') : undefined} aria-expanded={side.open} onclick={side.toggle}><Icon name="cloud" />{narrow ? '' : t('drive')}</button>{/if}
  <button type="button" class="btn btn-sm {narrow ? 'btn-icon' : ''}" aria-label={narrow ? t('trash') : undefined} onclick={() => (trash = true)}><Icon name="trash" />{narrow ? '' : t('trash')}</button>
  {#if !narrow}<button type="button" class="btn btn-sm" disabled={!query.data || loading} onclick={() => folderPicker.click()}><Icon name="folder" />{t('uploadFolder')}</button>{/if}
  <button type="button" class="btn btn-sm btn-primary" disabled={!query.data || loading} onclick={() => picker.click()}><Icon name="upload" />{t('upload')}</button>
</div>

<Failures {failures} />

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div
  class="relative transition-opacity {loading ? 'opacity-60 delay-150' : ''}"
  bind:this={list}
  inert={loading}
  aria-busy={loading}
  {@attach ahead}
  {onkeydown}
  ondragover={(event) => {
    if (!side?.dragged && !event.dataTransfer?.types.includes('Files')) return;
    event.preventDefault();
    dragging = true;
  }}
  ondragleave={(event) => !event.currentTarget.contains(event.relatedTarget as Node | null) && (dragging = false)}
  ondrop={drop}
>
  {#if query.data}
    {#if query.data.truncated}<div class="mb-3"><Notice type="warning">{t('truncated')}</Notice></div>{/if}
    {#key folder}
      <Table bind:this={table} label={t('label')} rows={query.data.entries} {columns} key={(entry) => entry.name} filter={t('filter')} bind:chosen nameOf={(entry) => entry.name} {toolbar}>
        {#snippet empty()}<EmptyState icon="folder" title={t('empty')} text={t('emptyText')}><button type="button" class="btn" onclick={() => picker.click()}>{t('upload')}</button></EmptyState>{/snippet}
      </Table>
    {/key}
    <p class="mt-2 text-xs text-subtle max-md:hidden">{t('keys')}</p>
  {:else if missing}
    <div class="card"><EmptyState icon="folder" title={t('gone')} text={t('goneText')}><a class="btn" href={here}>{t(source.kind === 'site' ? 'toRoot' : 'toProjects')}</a></EmptyState></div>
  {:else if query.isError}
    <div class="card"><ErrorState error={query.error} retry={() => query.refetch()} /></div>
  {:else}<div class="card"><Skeleton rows={8} /></div>{/if}
  {#if dragging}<div class="pointer-events-none absolute inset-0 z-10 grid place-content-center rounded-lg border-2 border-dashed border-accent bg-surface/90 text-[15px] font-semibold">{t(side?.dragged ? 'dropDrive' : 'drop')}</div>{/if}
</div>

{#if dialog?.kind === 'access'}
  {const { folder: at, entry } = $derived(dialog)}
  <PermissionsDialog {entry} path={join(at, entry.name)} onclose={() => (dialog = undefined)} ondone={() => refresh(at)} />
{:else if dialog}
  {const { kind, folder: at, entry, taken } = $derived(dialog)}
  <EntryDialog {kind} folder={at} {entry} {taken} onclose={() => (dialog = undefined)}
    ondone={(path) => {
      void refresh(at);
      if (kind === 'file') return void goto(editUrl(path));
      if (parentOf(path) !== at) void refresh(parentOf(path));
      else if (at === folder) focusNext = nameOf(path);
    }} />
{/if}
{#if comparing}<CompareDialog {...comparing} onclose={() => (comparing = undefined)} />{/if}
{#if moving}{const { folder: at, names } = $derived(moving)}<MoveDialog folder={at} {names} onclose={() => (moving = undefined)} ondone={moved} />{/if}
{#if trash}<TrashDialog onclose={() => (trash = false)} onrestored={() => void queryClient.invalidateQueries({ queryKey: source.key('files') })} />{/if}
{#if viewing}{const { entry, path } = $derived(viewing)}{#await import('./ImageView.svelte') then { default: ImageView }}<ImageView name={entry.name} size={entry.size} src={rawUrl(path)} onclose={() => (viewing = undefined)} />{/await}{/if}
{#if fetching}{const { folder: at, taken } = $derived(fetching)}<FetchDialog folder={at} {taken} onclose={() => (fetching = undefined)} ondone={() => refresh(at)} />{/if}
{#if searching !== undefined}<FileSearch folder={searching} {editUrl} onclose={() => (searching = undefined)} />{/if}

<style>
  .file { overflow-wrap: anywhere; white-space: normal; padding-block: 2px; }
  .file:hover { text-decoration: underline; text-underline-offset: 3px; }
  :global(.fixed-rows) .file { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
</style>
