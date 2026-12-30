<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { mainDomain, type Site } from './site.ts';

  const t = messages('sites.push', {
    title: 'Replace the files of {live}?', from: 'The files of {staging} take the place of those on the live site.',
    offline: 'The live site is offline while the files are copied, usually for a few seconds to minutes. Its scheduled commands pause.', files: 'All files of the live site are replaced, including uploads. Whatever visitors uploaded since you made the copy is no longer on the site.', databases: 'Databases are not pushed. Posts, orders and users of the live site stay as they are, and database changes made on the staging copy have to be repeated there.', config: 'Files with access data, such as .env and wp-config.php, are kept from the live site.',
    old: 'The old files are kept in the hidden folder .before-clone-… in the files of the live site. The panel deletes that folder after 7 days, so copy what you still need before that.', type: 'Type {live} to confirm', wrong: 'This does not match.', push: 'Replace the live files', cancel: 'Cancel',
  });
  let { site, live, onclose }: { site: Site; live: Schemas['SiteSummary']; onclose: () => void } = $props();
  let typed = $state('');
  const form = new Form(async () => {
    if (!form.check({ typed: typed.trim().toLowerCase() !== live.domain && t('wrong') })) return;
    await startJob(ok(api.POST('/sites/{site_id}/push', { params: { path: { site_id: site.id } } })), { log: true });
    onclose();
  }, ['typed']);
  const FACTS = [['power', 'offline'], ['folder', 'files'], ['database', 'databases'], ['key', 'config'], ['archive', 'old']] as const;
</script>

<Dialog title={t('title', { live: live.domain })} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <p class="text-[13px]">{t('from', { staging: mainDomain(site) })}</p>
    <ul class="grid gap-2.5 text-[13px]">
      {#each FACTS as [icon, key] (key)}<li class="flex gap-2.5"><Icon name={icon} class="mt-0.5 text-muted" /><span>{t(key)}</span></li>{/each}
    </ul>
    <TextField label={t('type', { live: live.domain })} bind:value={typed} mono autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('typed')} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('push')} busy={form.busy} danger />
  {/snippet}
</Dialog>
