<script lang="ts">
  import { ApiError } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { fileSource } from './source.ts';
  import { cleanFolder, ROOT } from './paths.ts';

  const t = messages('sites.move', {
    title: 'Move one entry|Move {count} entries', where: 'Move to folder', whereHelp: 'Inside the site’s files, e.g. public/images. Empty means the top folder. Nothing is replaced.',
    badFolder: 'Enter a folder inside the site’s files.', noFolder: 'This folder does not exist.', projectsHelp: 'Inside the projects, e.g. shop/src. Empty means the top folder. Nothing is replaced.', badProjectsFolder: 'Enter a folder inside the projects.', same: 'This is the folder they are in.', move: 'Move', cancel: 'Cancel',
  });
  type Props = { folder: string; names: string[]; onclose: () => void; ondone: (results: Schemas['FileResult'][], to: string) => void };
  let { folder, names, onclose, ondone }: Props = $props();
  const source = fileSource();
  // svelte-ignore state_referenced_locally
  let where = $state(folder === ROOT ? '' : folder);

  const form = new Form(async () => {
    const to = cleanFolder(where);
    if (!form.check({ where: (to === undefined && t(source.kind === 'site' ? 'badFolder' : 'badProjectsFolder')) || (to === folder && t('same')) })) return;
    let results;
    try {
      ({ results } = await source.move({ folder, names, to: to! }));
    } catch (error) {
      if (error instanceof ApiError && error.status === 404) throw new ApiError(404, error.code, t('noFolder'), 'where');
      throw error;
    }
    ondone(results, to!);
    onclose();
  }, ['where']);
</script>

<Dialog title={t('title', { count: names.length })} size="sm" {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <TextField label={t('where')} help={t(source.kind === 'site' ? 'whereHelp' : 'projectsHelp')} bind:value={where} mono autocomplete="off" autocapitalize="off" spellcheck={false} error={form.field('where')} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('move')} busy={form.busy} />
  {/snippet}
</Dialog>
