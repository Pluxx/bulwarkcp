<script lang="ts">
  import { onDestroy, tick } from 'svelte';
  import { page } from '$app/state';
  import { goto } from '$app/navigation';
  import { lastPlace, rememberPlace } from '#lib/features/drives/place.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import { guardLeave } from '../leave.ts';
  import FileManager from './FileManager.svelte';
  import { folderKey } from './folders.ts';
  import { cleanFolder, ROOT } from './paths.ts';
  import { setFileSource, type FileSource } from './source.ts';
  import UploadList from './UploadList.svelte';
  import { Uploads } from './uploads.svelte.ts';

  const t = messages('sites.files', { uploading: 'Files are still being uploaded. If you leave this tab, the rest is not sent.', sides: 'Side', site: 'Site files', workspace: 'Projects', drive: 'Cloud drive' });
  /** The component belongs to one source: another one needs a new one. */
  let { source }: { source: FileSource } = $props();
  // svelte-ignore state_referenced_locally
  setFileSource(source);
  const editing = $derived(page.url.searchParams.get('edit'));
  const folder = $derived(cleanFolder(page.url.searchParams.get('path') ?? ROOT) ?? ROOT);
  // svelte-ignore state_referenced_locally
  const uploads = new Uploads(source, (changed) => void queryClient.invalidateQueries({ queryKey: folderKey(source, changed) }));
  onDestroy(() => uploads.stop());

  // Moving between folders and the editor keeps this component and its uploads.
  guardLeave((to) => (uploads.active && !(to && to.pathname === page.url.pathname) ? t('uploading') : undefined));

  /** A cloud drive beside the list. Its code loads when it is opened. */
  const mayDrive = $derived(allowed('listDrives') && allowed('copyFromDrive'));
  let opened = $state(false);
  const beside = $derived(mayDrive && opened);
  let place = $state(lastPlace());
  $effect(() => rememberPlace(place));
  /** Phones show one of the two. */
  let front = $state<'files' | 'drive'>('drive');
  let dragged = $state.raw<() => void>();
  let sides = $state<HTMLElement>();
  /** Only a click moves the focus into the panel, not the way back from the editor. */
  let takeFocus = false;
  async function toggle() {
    opened = !opened;
    front = 'drive';
    takeFocus = opened;
    dragged = undefined;
    if (opened) return;
    await tick();
    sides?.querySelector<HTMLElement>('[data-side]')?.focus();
  }
  /** After copying on a phone, where the list is not on screen. */
  function showFiles(path: string) {
    front = 'files';
    void goto(path === ROOT ? page.url.pathname : `${page.url.pathname}?path=${encodeURIComponent(path)}`);
  }
  function ready(panel: HTMLElement) {
    if (takeFocus) panel.focus();
    takeFocus = false;
  }
</script>

<UploadList {uploads} />
{#if editing}
  {#key editing}{#await import('./FileEditor.svelte') then { default: FileEditor }}<FileEditor path={editing} />{/await}{/key}
{:else}
  <div class="stagger grid grid-cols-[minmax(0,1fr)] gap-5 {beside ? (place.wide ? 'lg:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]' : 'lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]') : ''}" bind:this={sides}>
    {#if beside}
      <div class="segmented justify-self-start lg:hidden" role="group" aria-label={t('sides')}>
        <button type="button" aria-pressed={front === 'files'} onclick={() => (front = 'files')}>{t(source.kind)}</button>
        <button type="button" aria-pressed={front === 'drive'} onclick={() => (front = 'drive')}>{t('drive')}</button>
      </div>
    {/if}
    <div class="stagger grid grid-cols-[minmax(0,1fr)] content-start gap-5 {beside && front === 'drive' ? 'max-lg:hidden' : ''}">
      <FileManager {folder} {uploads} side={mayDrive ? { open: beside, toggle, dragged } : undefined} />
    </div>
    {#if beside}
      <div class={front === 'files' ? 'max-lg:hidden' : ''}>
        {#await import('#lib/features/drives/DrivePanel.svelte')}<div class="card"><Skeleton rows={5} /></div>{:then { default: DrivePanel }}
          <DrivePanel {source} target={folder} bind:place onclose={toggle} onready={ready} onshow={showFiles} ondrag={(copy) => (dragged = copy)} />
        {/await}
      </div>
    {/if}
  </div>
{/if}
