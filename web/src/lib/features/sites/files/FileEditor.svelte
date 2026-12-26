<script lang="ts">
  import { onMount } from 'svelte';
  import { page } from '$app/state';
  import { api, ApiError, ok } from '#lib/api/client.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { queryClient } from '#lib/query.ts';
  import { toast, toastError } from '#lib/toast.svelte.ts';
  import CodeEditor from '#lib/ui/CodeEditor.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import DiffView from '../DiffView.svelte';
  import { guardLeave } from '../leave.ts';
  import { folderKey, siteId } from './folders.ts';
  import { languageOf, nameOf, parentOf, ROOT } from './paths.ts';

  const t = messages('sites.editor', {
    back: 'Back to the folder', save: 'Save', saved: 'Saved', unsaved: 'Not saved', download: 'Download', label: 'Content of {name}', leave: 'Your changes to {name} are not saved and would be lost.',
    binary: 'This file is not text', binaryText: 'It can be downloaded, but not edited here.', large: 'This file is too large for the editor', largeText: 'Files up to 2 MB can be edited here. Download it instead.', gone: 'This file does not exist', goneText: 'It was moved or deleted.',
    conflict: 'The file changed on the server while you were editing.', conflictText: 'Someone else, a deploy or the site itself saved another version. Nothing was overwritten yet.', deleted: 'The file was deleted on the server while you were editing.', deletedText: 'Save your version to create it again.',
    compare: 'Show the difference', hide: 'Hide the difference', mine: 'Save my version', theirs: 'Load the server’s version', diff: 'From the server’s version to yours', loaded: 'Loaded the version from the server', keys: 'Ctrl+S saves, Ctrl+F searches. Tab moves on; Ctrl+] indents.',
  });
  let { path }: { path: string } = $props();
  const id = siteId();
  const params = { path: { site_id: id } };
  const name = $derived(nameOf(path));
  const here = $derived(page.url.pathname);
  const back = $derived(parentOf(path) === ROOT ? here : `${here}?path=${encodeURIComponent(parentOf(path))}`);
  const raw = $derived(`/api/sites/${id}/files/raw?path=${encodeURIComponent(path)}`);

  let phase = $state<'loading' | 'ready' | 'binary' | 'error'>('loading');
  let error = $state.raw<unknown>();
  let text = $state.raw('');
  let stored = $state.raw('');
  let busy = $state(false);
  /** The other version, once a save was refused; `undefined` text means the file is gone. */
  let conflict = $state.raw<{ text: string | undefined; etag: string }>();
  let comparing = $state(false);
  let etag = '';
  /** The editor works with \n; files from Windows get their line ends back. */
  let lineEnd = '\n';
  const dirty = $derived(phase === 'ready' && text !== stored);
  guardLeave(() => (dirty ? t('leave', { name }) : undefined));

  const read = () => ok(api.GET('/sites/{site_id}/files/content', { params: { ...params, query: { path } } }));
  const normal = (content: string) => content.replace(/\r\n?/g, '\n');

  async function load() {
    phase = 'loading';
    try {
      const file = await read();
      show(file.text, file.etag);
      phase = file.binary ? 'binary' : 'ready';
    } catch (reason) {
      error = reason;
      phase = 'error';
    }
  }
  function show(content: string, version: string) {
    lineEnd = content.includes('\r\n') ? '\r\n' : '\n';
    text = stored = normal(content);
    etag = version;
    conflict = undefined;
    comparing = false;
  }
  onMount(() => void load());

  async function save() {
    if (busy || (!dirty && !conflict)) return;
    busy = true;
    const sent = text;
    try {
      const answer = await ok(api.PUT('/sites/{site_id}/files/content', { params, body: { path, text: lineEnd === '\n' ? sent : sent.replaceAll('\n', lineEnd), ...(etag && { etag }) } }));
      etag = answer.etag;
      stored = sent;
      conflict = undefined;
      comparing = false;
      void queryClient.invalidateQueries({ queryKey: folderKey(id, parentOf(path)) });
    } catch (reason) {
      if (reason instanceof ApiError && reason.status === 409) await readOther();
      else toastError(reason);
    } finally {
      busy = false;
    }
  }
  async function readOther() {
    try {
      const other = await read();
      conflict = { text: normal(other.text), etag: other.etag };
    } catch (reason) {
      if (reason instanceof ApiError && reason.status === 404) conflict = { text: undefined, etag: '' };
      else toastError(reason);
    }
  }
  /** Overwrites exactly the version the person was told about: a third one is a new conflict. */
  function keepMine() {
    etag = conflict!.etag;
    void save();
  }
  function takeTheirs() {
    show(conflict!.text ?? '', conflict!.etag);
    toast(t('loaded'), { type: 'info' });
  }
  const code = $derived(error instanceof ApiError ? error.status : 0);
</script>

<div class="flex flex-wrap items-center gap-2">
  <a class="btn btn-ghost btn-sm btn-icon -ms-1.5" href={back} aria-label={t('back')} title={t('back')}><Icon name="arrow-left" /></a>
  <h2 class="min-w-0 flex-1 font-mono max-sm:basis-3/4 text-[13px] font-semibold break-all">{path}</h2>
  {#if phase === 'ready'}
    <span class="text-xs text-muted" role="status">{dirty ? t('unsaved') : t('saved')}</span>
    <a class="btn btn-sm" href={raw} download={name}><Icon name="download" />{t('download')}</a>
    <button type="button" class="btn btn-sm btn-primary" disabled={!dirty || Boolean(conflict)} aria-busy={busy} onclick={save}><Icon name={busy ? 'loader' : 'save'} class={busy ? 'spin' : ''} />{t('save')}</button>
  {/if}
</div>

{#if conflict}
  <Notice type="warning">
    <div role="alert"><p class="font-medium">{conflict.text === undefined ? t('deleted') : t('conflict')}</p><p>{conflict.text === undefined ? t('deletedText') : t('conflictText')}</p></div>
    <div class="mt-2 flex flex-wrap gap-2">
      {#if conflict.text !== undefined}
        <button type="button" class="btn btn-sm" aria-expanded={comparing} onclick={() => (comparing = !comparing)}>{comparing ? t('hide') : t('compare')}</button>
        <button type="button" class="btn btn-sm" onclick={takeTheirs}>{t('theirs')}</button>
      {/if}
      <button type="button" class="btn btn-sm" aria-busy={busy} onclick={keepMine}>{t('mine')}</button>
    </div>
  </Notice>
  {#if comparing && conflict.text !== undefined}<DiffView label={t('diff')} before={conflict.text} after={text} />{/if}
{/if}

{#if phase === 'ready'}
  <CodeEditor label={t('label', { name })} bind:value={text} language={languageOf(path)} class="h-[calc((100dvh-var(--keyboard))*.65)] min-h-64" onsave={save} />
  <p class="text-xs text-subtle max-md:hidden">{t('keys')}</p>
{:else if phase === 'loading'}
  <Skeleton class="h-96" />
{:else}
  <div class="card">
    {#if phase === 'binary' || code === 413}
      <EmptyState icon="file" title={phase === 'binary' ? t('binary') : t('large')} text={phase === 'binary' ? t('binaryText') : t('largeText')}><a class="btn" href={raw} download={name}><Icon name="download" />{t('download')}</a></EmptyState>
    {:else if code === 404}<EmptyState icon="file" title={t('gone')} text={t('goneText')}><a class="btn" href={back}>{t('back')}</a></EmptyState>
    {:else}<ErrorState {error} retry={load} />{/if}
  </div>
{/if}
