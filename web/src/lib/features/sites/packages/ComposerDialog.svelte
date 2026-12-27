<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { isPagePath } from '../settings/form.ts';

  const t = messages('sites.composerDialog', {
    title: 'Update the Composer packages?', copy: 'The update is tried on a copy first. The site changes only if that works.', back: 'Then the panel opens the page below. If it fails, the packages from before come back.', allowed: 'Only versions that composer.json allows are installed. The database is not changed: a package that needs a database update is not finished by this.',
    page: 'Page to open afterwards', badPage: 'Enter a path such as / or /status.', install: 'Install updates', cancel: 'Cancel',
  });
  let { siteId, onclose }: { siteId: number; onclose: () => void } = $props();
  let path = $state('/');
  const form = new Form(async () => {
    if (!form.check({ check_path: !isPagePath(path.trim()) && t('badPage') })) return;
    await startJob(ok(api.POST('/sites/{site_id}/composer', { params: { path: { site_id: siteId } }, body: { install: true, check_path: path.trim() } })), { log: true });
    onclose();
  }, ['check_path']);
</script>

<Dialog title={t('title')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <div class="grid gap-2 text-[13px]"><p>{t('copy')} {t('back')}</p><p class="text-muted">{t('allowed')}</p></div>
    <TextField label={t('page')} bind:value={path} mono maxlength={500} autocomplete="off" autocapitalize="off" spellcheck={false} class="max-w-sm" required error={form.field('check_path')} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('install')} busy={form.busy} />
  {/snippet}
</Dialog>
