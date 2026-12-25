<script lang="ts">
  import { api, ApiError, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { siteId } from './folders.ts';
  import { badName, cleanFolder, join, ROOT, type Entry } from './paths.ts';

  const t = messages('sites.entry', {
    folder: 'New folder', file: 'New file', rename: 'Rename or move “{name}”', name: 'Name', where: 'Folder', whereHelp: 'Inside the site’s files, e.g. public/images. Empty means the top folder. The folder has to exist.',
    noName: 'Enter a name without a slash.', taken: 'Something with this name exists here already.', badFolder: 'Enter a folder inside the site’s files.', noFolder: 'This folder does not exist.',
    createFolder: 'Create folder', createFile: 'Create file', save: 'Save', cancel: 'Cancel',
  });
  type Props = { kind: 'folder' | 'file' | 'rename'; folder: string; entry?: Entry; taken: string[]; onclose: () => void; ondone: (path: string) => void };
  let { kind, folder, entry, taken, onclose, ondone }: Props = $props();
  const id = siteId();
  const params = { path: { site_id: id } };
  // The dialog lives as long as its question.
  // svelte-ignore state_referenced_locally
  let name = $state(entry?.name ?? '');
  // svelte-ignore state_referenced_locally
  let where = $state(folder === ROOT ? '' : folder);

  const form = new Form(async () => {
    const target = kind === 'rename' ? cleanFolder(where) : folder;
    const clean = name.trim();
    if (!form.check({ name: (badName(clean) && t('noName')) || (target === folder && clean !== entry?.name && taken.includes(clean) && t('taken')), where: target === undefined && t('badFolder') })) return;
    const path = join(target!, clean);
    if (kind === 'folder') await ok(api.POST('/sites/{site_id}/files/mkdir', { params, body: { path } }));
    else if (kind === 'file') await create(path);
    else if (path !== join(folder, entry!.name)) await move(path, target!);
    ondone(path); // needs what the dialog was opened with
    onclose();
  }, ['name', 'where']);

  /** As an upload, because that never replaces a file, also one that the list doesn't show. */
  async function create(path: string) {
    try {
      await ok(api.PUT('/sites/{site_id}/files/raw', { params: { ...params, query: { path, offset: 0, final: true, overwrite: false } }, headers: { 'Content-Type': 'application/octet-stream' }, body: '', bodySerializer: (body) => body }));
    } catch (error) {
      if (error instanceof ApiError && error.status === 409) throw new ApiError(409, error.code, t('taken'), 'name');
      throw error;
    }
  }

  async function move(path: string, target: string) {
    try {
      await ok(api.POST('/sites/{site_id}/files/rename', { params, body: { from: join(folder, entry!.name), to: path } }));
    } catch (error) {
      if (error instanceof ApiError && error.status === 404 && target !== folder) throw new ApiError(404, error.code, t('noFolder'), 'where');
      if (error instanceof ApiError && error.status === 409) throw new ApiError(409, error.code, t('taken'), 'name');
      throw error;
    }
  }
</script>

<Dialog title={kind === 'rename' ? t('rename', { name: entry!.name }) : t(kind)} size="sm" {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <TextField label={t('name')} bind:value={name} mono maxlength={255} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('name')} />
    {#if kind === 'rename'}<TextField label={t('where')} help={t('whereHelp')} bind:value={where} mono autocomplete="off" autocapitalize="off" spellcheck={false} error={form.field('where')} />{/if}
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={kind === 'folder' ? t('createFolder') : kind === 'file' ? t('createFile') : t('save')} busy={form.busy} />
  {/snippet}
</Dialog>
