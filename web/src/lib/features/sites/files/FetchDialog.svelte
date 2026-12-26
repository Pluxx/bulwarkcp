<script lang="ts">
  import { api, ApiError, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { jobOver, startJob } from '#lib/jobs.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { siteId } from './folders.ts';
  import { badName, nameInUrl, ROOT } from './paths.ts';

  const t = messages('sites.fetch', {
    title: 'Load a file from a URL', into: 'The server loads the file into the folder “{folder}”.', root: 'The server loads the file into the top folder of the site’s files.', url: 'Address', urlHelp: 'It has to be reachable on the internet without signing in.', noUrl: 'Enter the full address with https://.',
    name: 'File name', nameHelp: 'Optional. Empty takes the name from the address.', nameNow: 'Optional. Empty takes the name from the address: {name}', noName: 'Enter a name without a slash.', needName: 'The address has no file name. Enter one.', taken: 'Something with this name exists here already. Choose another name or replace it.', overwrite: 'Replace a file that exists already', load: 'Load file', cancel: 'Cancel',
  });
  let { folder, taken, onclose, ondone }: { folder: string; taken: string[]; onclose: () => void; ondone: () => unknown } = $props();
  const id = siteId();
  let url = $state('');
  let name = $state('');
  let overwrite = $state(false);
  const found = $derived(nameInUrl(url.trim()));

  const form = new Form(async () => {
    const wanted = name.trim();
    const isUrl = /^https?:\/\/[^/\s]+/i.test(url.trim());
    if (!form.check({
      url: !isUrl && t('noUrl'),
      name: isUrl && ((wanted && badName(wanted) && t('noName')) || (!wanted && !found && t('needName')) || (!overwrite && taken.includes(wanted || found) && t('taken'))),
    })) return;
    try {
      const job = await startJob(ok(api.POST('/sites/{site_id}/files/fetch', { params: { path: { site_id: id } }, body: { url: url.trim(), folder, name: wanted, overwrite } })));
      void jobOver(job).then(ondone);
    } catch (error) {
      if (error instanceof ApiError && error.code === 'exists' && !error.field) throw new ApiError(409, error.code, t('taken'), 'name');
      throw error;
    }
    onclose();
  }, ['url', 'name']);
</script>

<Dialog title={t('title')} size="sm" {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    <p class="text-[13px] [overflow-wrap:anywhere] text-muted">{folder === ROOT ? t('root') : t('into', { folder })}</p>
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <TextField label={t('url')} type="url" help={t('urlHelp')} bind:value={url} placeholder="https://" maxlength={2000} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('url')} />
    <TextField label={t('name')} help={found ? t('nameNow', { name: found }) : t('nameHelp')} class="[overflow-wrap:anywhere]" bind:value={name} mono maxlength={200} autocomplete="off" autocapitalize="off" spellcheck={false} error={form.field('name')} />
    <Checkbox label={t('overwrite')} bind:checked={overwrite} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('load')} busy={form.busy} />
  {/snippet}
</Dialog>
