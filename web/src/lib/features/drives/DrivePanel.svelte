<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { tick } from 'svelte';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { folderOptions } from '#lib/features/sites/files/folders.ts';
  import { join, nameOf, parentOf, ROOT, shortList, trailOf } from '#lib/features/sites/files/paths.ts';
  import { MediaQuery } from 'svelte/reactivity';
  import type { FileSource } from '#lib/features/sites/files/source.ts';
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { jobOver, startJob } from '#lib/jobs.svelte.ts';
  import { queryClient } from '#lib/query.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Menu, { type MenuItem } from '#lib/ui/Menu.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { widthOf } from '#lib/ui/width.ts';
  import ConnectDrive from './ConnectDrive.svelte';
  import CopyDialog, { type Answer } from './CopyDialog.svelte';
  import { driveFilesOptions, drivesOptions, isClosed, isMissing, labelsOf, leftOut, mustAsk, namesOf, questionsOf, serviceOf, setOpen, type Drive, type DriveEntry, type Questions } from './drives.ts';
  import type { DrivePlace } from './place.ts';

  const t = messages('drives.panel', {
    title: 'Cloud drive', close: 'Close the cloud drive', wider: 'Make this side wider', narrower: 'Make this side narrower', choose: 'Drive: {name}', reload: 'Read this folder again', manage: 'Manage your drives', connect: 'Connect a drive',
    none: 'No drive connected', noneText: 'Connect your Google Drive or OneDrive to copy files from there.',
    closed: '“{name}” is closed', closedText: 'Opening it asks who you are, and after an hour without use it closes again.', open: 'Open', ended: 'The access has ended', endedText: '{service} no longer accepts the sign-in for “{name}”.', again: 'Connect again',
    path: 'Folder in the drive', files: 'Files in the drive', name: 'Name', size: 'Size', modified: 'Changed', actions: 'Actions', more: 'Actions for {name}', filter: 'Filter this folder', openFolder: 'Open',
    opening: 'Opening “{folder}”. This can take a few seconds.', opened: '“{folder}”: one entry|“{folder}”: {count} entries', empty: 'This folder is empty', gone: 'This folder is not in the drive any more', goneText: 'It was moved, renamed or deleted.', toTop: 'Open the top folder',
    truncated: 'This folder has more entries than can be shown. Move some into a folder of their own.', twice: 'One name occurs more than once and is not shown. Rename those files in the drive to copy them.|{count} names occur more than once and are not shown. Rename those files in the drive to copy them.',
    document: 'Google document', documents: 'A Google document has no size. It is copied as an Office file.',
    chosen: 'One entry chosen|{count} entries chosen', tooMany: 'Choose at most 200 at once.', copyTo: 'Copy to “{folder}”', target: 'Copies go to “{folder}”.', clear: 'Choose none', site: 'Site files', workspace: 'Projects', agent: 'A coding agent in this workspace can read what you copy.',
    clash: 'Left out, because a file and a folder have the same name: {names}', leftOut: 'One file was left out|{count} files were left out', leftWhy: 'What exists already or could be run is left out. To copy it, open its folder in the drive and choose the file itself.', showFiles: 'Show the files',
    keys: 'Keyboard: arrow keys move, Enter opens a folder, Space chooses, Ctrl+A chooses all, Backspace goes up.',
  });
  type Props = {
    source: FileSource;
    /** The folder that is open on the left; copies go there. */
    target: string;
    place: DrivePlace;
    onclose: () => void;
    /** Gets the panel once it is on screen. */
    onready: (panel: HTMLElement) => void;
    /** Brings the list with this folder on screen, where only one side fits. */
    onshow: (folder: string) => void;
    /** While something is dragged: what a drop on the left list does. */
    ondrag: (copy: (() => void) | undefined) => void;
  };
  let { source, target, place = $bindable(), onclose, onready, onshow, ondrag }: Props = $props();
  const folderName = (path: string) => (path === ROOT ? t(source.kind) : path);
  const targetName = $derived(folderName(target));
  const oneSide = new MediaQuery('width < 64rem');

  const drives = createQuery(drivesOptions);
  const labels = $derived(labelsOf(drives.data ?? []));
  const drive = $derived(drives.data?.find(({ id }) => id === place.drive) ?? drives.data?.find(({ open }) => open) ?? drives.data?.[0]);
  const folder = $derived(place.folder);
  const usable = $derived(drive !== undefined && drive.open && !drive.signed_out);
  const query = createQuery(() => ({ ...driveFilesOptions(drive?.id ?? 0, folder), enabled: usable }));
  const showing = $derived(usable && !isClosed(query.error));
  const hereName = $derived(folder === ROOT ? (drive?.name ?? '') : nameOf(folder));
  const news = $derived(!showing || query.isError ? '' : query.data ? t('opened', { folder: hereName, count: query.data.entries.length }) : t('opening', { folder: hereName }));

  let table = $state<{ chooseAll: () => void }>();
  let chosen = $state<(string | number)[]>([]);
  const picked = $derived((query.data?.entries ?? []).filter(({ name }) => chosen.includes(name)));
  let asking = $state.raw<{ drive: number; from: string; to: string; asks: Questions }>();
  let connecting = $state.raw<{ again?: Drive }>();
  let busy = $state(false);
  let area = $state<HTMLElement>();

  // Keyboard: the buttons with data-drive-entry are the rows.
  const rows = () => [...(area?.querySelectorAll<HTMLElement>('[data-drive-entry]') ?? [])];
  const focusEntry = (name?: string) => (rows().find((row) => row.dataset.driveEntry === name) ?? rows()[0] ?? area)?.focus();
  let focusNext: string | undefined;
  /** The list goes away while the next folder loads, so the focus waits at its place. */
  async function show(path: string, focus = '') {
    chosen = [];
    focusNext = focus;
    place.folder = path;
    await tick();
    area?.focus();
  }
  $effect(() => {
    if (!query.data || !showing || focusNext === undefined) return;
    const name = focusNext;
    focusNext = undefined;
    // Not if the person went elsewhere meanwhile.
    void tick().then(() => (area?.contains(document.activeElement) || document.activeElement === document.body) && focusEntry(name));
  });
  function choose(id: number) {
    if (id === drive?.id) return;
    place.drive = id;
    void show(ROOT);
  }
  async function open({ id }: Drive) {
    busy = true;
    const done = await attempt(() => ok(api.POST('/drives/{id}/open', { params: { path: { id } } })));
    busy = false;
    if (!done) return;
    place.drive = id;
    focusNext = '';
    setOpen(id, true);
    await tick();
    area?.focus();
  }

  /** Goes on by itself: the identity was confirmed for the sign-in a moment ago, so this rarely asks again. */
  function connected(drive: Drive) {
    if (drive.id !== place.drive) place.folder = ROOT;
    place.drive = drive.id;
    void open(drive);
  }

  const toggle = (name: string) => (chosen = chosen.includes(name) ? chosen.filter((one) => one !== name) : [...chosen, name]);
  function onkeydown(event: KeyboardEvent) {
    const row = event.target as HTMLElement;
    const name = row.dataset?.driveEntry;
    if (name === undefined || event.altKey) return;
    const all = rows();
    if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'a') {
      event.preventDefault();
      table?.chooseAll();
      return;
    }
    if (event.ctrlKey || event.metaKey) return;
    const at = all.indexOf(row);
    const act = {
      ArrowDown: () => all[at + 1]?.focus(),
      ArrowUp: () => all[at - 1]?.focus(),
      Backspace: () => folder !== ROOT && void show(parentOf(folder), nameOf(folder)),
      ' ': () => toggle(name),
    }[event.key];
    if (!act) return;
    event.preventDefault();
    act();
  }

  async function send(id: number, from: string, to: string, { names, overwrite, code }: Answer) {
    try {
      const body = { paths: names.map((name) => join(from, name)), folder: to, ...source.target, ...(overwrite && { overwrite }), ...(code && { code }) };
      const ending = ({ result }: Schemas['Job']) => {
        const { all, inFolders } = leftOut(result);
        if (all) return { type: 'warning' as const, message: t('leftOut', { count: all }), detail: inFolders === all ? t('leftWhy') : result, fades: false };
        return oneSide.current ? { action: { label: t('showFiles'), run: () => onshow(to) } } : undefined;
      };
      const job = await startJob(ok(api.POST('/drives/{id}/copy', { params: { path: { id } }, body })), { ending });
      // Also what was copied before a job failed or was cancelled.
      void jobOver(job).then(() => queryClient.invalidateQueries({ queryKey: source.key('files') }));
    } catch (error) {
      if (isClosed(error)) {
        asking = undefined;
        setOpen(id, false);
      }
      throw error;
    }
    asking = undefined;
    chosen = [];
    await tick();
    if (document.activeElement === document.body) focusEntry(names[0]);
  }
  /** Asks only when there is something to decide. */
  async function copy(entries: DriveEntry[]) {
    if (!drive || !entries.length || busy) return;
    const [id, from, to] = [drive.id, folder, target];
    busy = true;
    await attempt(async () => {
      const { entries: left } = await queryClient.fetchQuery(folderOptions(source, to));
      const asks = questionsOf(entries, left, source.kind === 'workspace');
      if (asks.clashes.length) toast(t('clash', { names: shortList(asks.clashes.map(({ name }) => name)) }), { type: 'warning' });
      const names = namesOf(asks, { overwrite: false, code: false });
      if (mustAsk(asks)) asking = { drive: id, from, to, asks };
      else if (names.length) await send(id, from, to, { names, overwrite: false, code: false });
    });
    busy = false;
  }
  function startDrag(event: DragEvent, entry: DriveEntry) {
    const entries = picked.includes(entry) ? picked : [entry];
    if (!event.dataTransfer || entries.length > 200) return event.preventDefault();
    event.dataTransfer.effectAllowed = 'copy';
    event.dataTransfer.setData('application/x-bulwarkcp-drive', '1'); // Firefox drags nothing without data
    ondrag(() => void copy(entries));
  }

  const items = $derived<MenuItem[]>([
    ...(drives.data ?? []).map((one, i) => ({ label: labels[i]!, checked: one.id === drive?.id, run: () => choose(one.id) })),
    ...(showing ? [{ label: t('reload'), icon: 'refresh' as const, separated: true, run: () => void query.refetch() }] : []),
    { label: t('connect'), icon: 'plus', separated: !showing, run: () => (connecting = {}) },
    { label: t('manage'), icon: 'settings', href: '/account/drives' },
  ]);
  const itemsOf = (entry: DriveEntry): MenuItem[] => [
    ...(entry.dir ? [{ label: t('openFolder'), icon: 'folder' as const, run: () => void show(join(folder, entry.name)) }] : []),
    { label: t('copyTo', { folder: targetName }), icon: 'copy', run: () => void copy([entry]) },
  ];
  let width = $state(0);
  /** Without room for columns the details stand below the name. A long list has rows of one height, so it keeps them. */
  const compact = $derived(width < 560 && (query.data?.entries.length ?? 0) <= 200);
  const details: Column<DriveEntry>[] = [
    { key: 'size', label: t('size'), value: (entry) => (entry.dir ? null : entry.size), cell: size, num: true, from: 'sm' },
    { key: 'modified', label: t('modified'), value: (entry) => entry.modified, cell: modified, from: 'xl' },
  ];
  const columns = $derived<Column<DriveEntry>[]>([
    // The space sorts folders before files.
    { key: 'name', label: t('name'), value: (entry) => (entry.dir ? ' ' : '') + entry.name, cell: name },
    ...(compact ? [] : details),
    { key: 'actions', label: t('actions'), quiet: true, cell: actions, num: true },
  ]);
</script>

{#snippet name(entry: DriveEntry)}
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <span class="flex min-w-0 items-center gap-2" draggable="true" ondragstart={(event) => startDrag(event, entry)} ondragend={() => ondrag(undefined)}>
    <Icon name={entry.dir ? 'folder' : 'file'} class={entry.dir ? 'text-fg' : 'text-subtle'} />
    {#if entry.dir}<button type="button" class="entry font-medium" data-drive-entry={entry.name} onclick={() => void show(join(folder, entry.name))}>{entry.name}</button>
    {:else}<button type="button" class="entry" data-drive-entry={entry.name} aria-pressed={chosen.includes(entry.name)} onclick={() => toggle(entry.name)}>{entry.name}</button>{/if}
  </span>
  {#if compact}<span class="block ps-6 text-xs text-muted">{#if !entry.dir}{@render size(entry)}{' · '}{/if}<Time at={entry.modified} /></span>{/if}
{/snippet}
{#snippet out()}{#if folder === ROOT}<button type="button" class="btn" onclick={() => void query.refetch()}>{t('reload')}</button>{:else}<button type="button" class="btn" onclick={() => void show(ROOT)}>{t('toTop')}</button>{/if}{/snippet}
{#snippet size(entry: DriveEntry)}{#if entry.dir}{''}{:else if entry.size < 0}<span class="text-muted">{t('document')}</span>{:else}{bytes(entry.size)}{/if}{/snippet}
{#snippet modified(entry: DriveEntry)}<Time at={entry.modified} />{/snippet}
{#snippet actions(entry: DriveEntry)}<Menu label={t('more', { name: entry.name })} items={itemsOf(entry)} />{/snippet}
<!-- Stays on screen in a long list, and says where copies go before anything is chosen. -->
{#snippet bar()}
  {const over = $derived(picked.length > 200)}
  <div class="card sticky top-2 z-[2] flex min-h-12 flex-wrap items-center gap-x-2 gap-y-1 px-3 py-1.5 text-[13px]">
    <span class="min-w-0 flex-1 basis-32 [overflow-wrap:anywhere]" role="status">{over ? t('tooMany') : picked.length ? t('chosen', { count: picked.length }) : t('target', { folder: targetName })}</span>
    {#if picked.length}
      <button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('clear')} onclick={() => { chosen = []; focusEntry(); }}><Icon name="x" /></button>
      <button type="button" class="btn btn-sm btn-primary max-w-full min-w-0" disabled={over} aria-busy={busy} onclick={() => void copy(picked)}><Icon name="copy" /><span class="truncate">{t('copyTo', { folder: target === ROOT ? targetName : nameOf(target) })}</span></button>
    {/if}
  </div>
{/snippet}

<section class="grid min-w-0 grid-cols-[minmax(0,1fr)] content-start gap-3 outline-none" aria-label={t('title')} tabindex="-1" {@attach onready} {@attach widthOf((now) => (width = now))}>
  <header class="flex min-h-[1.875rem] flex-wrap items-center gap-2">
    <h2 class="me-auto text-[15px] font-semibold">{t('title')}</h2>
    {#if drive}
      <Menu label={t('choose', { name: drive.name })} class="btn btn-sm max-w-56 min-w-0" {items}>
        {#snippet trigger()}<span class="truncate">{drive.name}</span><Icon name="chevron-down" />{/snippet}
      </Menu>
    {/if}
    <button type="button" class="btn btn-ghost btn-sm btn-icon max-lg:hidden" aria-label={place.wide ? t('narrower') : t('wider')} onclick={() => (place.wide = !place.wide)}><Icon name={place.wide ? 'chevron-right' : 'chevron-left'} /></button>
    <button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('close')} onclick={onclose}><Icon name="x" /></button>
  </header>
  <p class="sr-only" role="status">{news}</p>

  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div class="flex flex-col gap-3 outline-none" bind:this={area} tabindex="-1" {onkeydown}>
    {#if !drives.data}
      <div class="card">{#if drives.isError}<ErrorState error={drives.error} retry={() => drives.refetch()} />{:else}<Skeleton rows={5} />{/if}</div>
    {:else if !drive}
      <div class="card"><EmptyState heading="h3" icon="cloud" title={t('none')} text={t('noneText')}><button type="button" class="btn btn-primary" onclick={() => (connecting = {})}><Icon name="plus" />{t('connect')}</button></EmptyState></div>
    {:else if drive.signed_out}
      <div class="card"><EmptyState heading="h3" icon="offline" title={t('ended')} text={t('endedText', { service: serviceOf(drive.kind), name: drive.name })}><button type="button" class="btn btn-primary" onclick={() => (connecting = { again: drive })}><Icon name="refresh" />{t('again')}</button></EmptyState></div>
    {:else if !showing}
      <div class="card"><EmptyState heading="h3" icon="lock" title={t('closed', { name: drive.name })} text={t('closedText')}><button type="button" class="btn btn-primary" aria-busy={busy} onclick={() => void open(drive)}>{t('open')}</button></EmptyState></div>
    {:else}
      <nav class="min-w-0" aria-label={t('path')}>
        <ol class="flex flex-wrap items-center text-[13px]">
          {#each [{ name: drive.name, path: ROOT }, ...trailOf(folder)] as step, i (step.path)}
            <li class="flex min-w-0 items-center">{#if i}<Icon name="chevron-right" class="size-3.5 text-subtle" />{/if}{#if step.path === folder}<span class="px-1.5 py-0.5 font-semibold break-all" aria-current="location">{step.name}</span>{:else}<button type="button" class="link px-1.5 py-0.5 text-start break-all" onclick={() => void show(step.path)}>{step.name}</button>{/if}</li>
          {/each}
        </ol>
      </nav>
      {#if query.data}
        {#if query.data.truncated}<Notice type="warning">{t('truncated')}</Notice>{/if}
        {#if query.data.twice}<Notice type="warning">{t('twice', { count: query.data.twice })}</Notice>{/if}
        {#if query.data.entries.length}{@render bar()}{/if}
        {#if source.kind === 'workspace'}<p class="text-xs text-muted">{t('agent')}</p>{/if}
        {#key `${drive.id}/${folder}`}
          <Table bind:this={table} label={t('files')} rows={query.data.entries} {columns} key={(entry) => entry.name} filter={query.data.entries.length ? t('filter') : undefined} bind:chosen nameOf={(entry) => entry.name}>
            {#snippet empty()}<EmptyState heading="h3" icon="folder" title={t('empty')}>{@render out()}</EmptyState>{/snippet}
          </Table>
        {/key}
        {#if query.data.entries.some((entry) => !entry.dir && entry.size < 0)}<p class="text-xs text-muted">{t('documents')}</p>{/if}
        <p class="text-xs text-subtle max-md:hidden">{t('keys')}</p>
      {:else if isMissing(query.error)}
        <div class="card"><EmptyState heading="h3" icon="folder" title={t('gone')} text={t('goneText')}>{@render out()}</EmptyState></div>
      {:else if query.isError}
        <div class="card"><ErrorState error={query.error} retry={() => query.refetch()} /></div>
      {:else}
        <p class="text-[13px] text-muted">{news}</p>
        <div class="card" aria-hidden="true"><Skeleton rows={6} /></div>
      {/if}
    {/if}
  </div>
</section>

{#if asking}{const { drive: id, from, to, asks } = $derived(asking)}<CopyDialog folder={folderName(to)} {asks} onclose={() => (asking = undefined)} send={(answer) => send(id, from, to, answer)} />{/if}
{#if connecting}<ConnectDrive again={connecting.again} onclose={() => (connecting = undefined)} onconnected={connected} />{/if}

<style>
  .entry { min-width: 0; overflow-wrap: anywhere; text-align: start; white-space: normal; padding-block: 2px; }
  .entry:hover { text-decoration: underline; text-underline-offset: 3px; }
  .entry[aria-pressed='true'] { font-weight: 600; }
  :global(.fixed-rows) .entry { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
</style>
