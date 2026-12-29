<script lang="ts">
  import { onDestroy } from 'svelte';
  import { page } from '$app/state';
  import { messages } from '#lib/i18n/index.ts';
  import { queryClient } from '#lib/query.ts';
  import { guardLeave } from '../leave.ts';
  import FileManager from './FileManager.svelte';
  import { folderKey } from './folders.ts';
  import { cleanFolder, ROOT } from './paths.ts';
  import { setFileSource, type FileSource } from './source.ts';
  import UploadList from './UploadList.svelte';
  import { Uploads } from './uploads.svelte.ts';

  const t = messages('sites.files', { uploading: 'Files are still being uploaded. If you leave this tab, the rest is not sent.' });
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
</script>

<UploadList {uploads} />
{#if editing}
  {#key editing}{#await import('./FileEditor.svelte') then { default: FileEditor }}<FileEditor path={editing} />{/await}{/key}
{:else}
  <FileManager {folder} {uploads} />
{/if}
