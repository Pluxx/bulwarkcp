<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { sitesOptions } from '#lib/features/sites/queries.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextArea from '#lib/ui/TextArea.svelte';
  import TextField from '#lib/ui/TextField.svelte';

  const t = messages('certificates.upload', {
    title: 'Upload a certificate', intro: 'For a certificate you bought. It does not renew by itself: upload the next one under the same name before it ends.',
    name: 'Name', nameHelp: 'Lowercase letters, digits, dots and dashes.', nameBad: 'Use up to 60 lowercase letters, digits, dots and dashes.', site: 'Site', noSite: 'No site, only store it',
    certificate: 'Certificate', certificateHelp: 'The PEM text of your certificate, followed by the intermediate certificates.', key: 'Private key', keyHelp: 'The PEM text without a passphrase. It is stored encrypted and never shown again.',
    missing: 'Paste the PEM text or choose a file.', file: 'Choose a file', fileOf: 'Choose a file for: {field}', submit: 'Upload certificate', cancel: 'Cancel', tooLarge: 'This file is too large for a PEM file.',
  });
  let { name: given = '', onclose }: { name?: string; onclose: () => void } = $props();
  const sites = createQuery(() => sitesOptions());
  // svelte-ignore state_referenced_locally
  let name = $state(given);
  let siteId = $state(0);
  let certificate = $state('');
  let key = $state('');

  const form = new Form(async () => {
    if (!form.check({ name: !/^[a-z0-9][a-z0-9.-]{0,59}$/.test(name.trim()) && t('nameBad'), certificate_pem: !certificate.trim() && t('missing'), key_pem: !key.trim() && t('missing') })) return;
    await startJob(ok(api.POST('/certificates/upload', { body: { name: name.trim(), certificate_pem: certificate, key_pem: key, ...(siteId && { site_id: siteId }) } })));
    onclose();
  }, ['name', 'certificate_pem', 'key_pem', 'site_id']);

  async function read(event: Event & { currentTarget: HTMLInputElement }, field: 'certificate_pem' | 'key_pem') {
    const file = event.currentTarget.files?.[0];
    event.currentTarget.value = '';
    if (!file) return;
    if (file.size > (field === 'key_pem' ? 20_000 : 100_000)) return void form.check({ [field]: t('tooLarge') });
    const text = await file.text();
    if (field === 'key_pem') key = text;
    else certificate = text;
  }
</script>

{#snippet picker(field: 'certificate_pem' | 'key_pem', label: string)}
  <label class="btn btn-sm focus-within:outline-2 focus-within:outline-offset-2 focus-within:outline-focus">
    {t('file')}<input type="file" class="sr-only" accept=".pem,.crt,.cer,.key,.txt" aria-label={t('fileOf', { field: label })} onchange={(event) => read(event, field)} />
  </label>
{/snippet}

<Dialog title={t('title')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    <p class="text-[13px] text-muted">{t('intro')}</p>
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <TextField label={t('name')} help={t('nameHelp')} bind:value={name} mono maxlength={60} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('name')} />
    <Select label={t('site')} bind:value={siteId} options={[{ value: 0, label: t('noSite') }, ...(sites.data ?? []).map((site) => ({ value: site.id, label: site.domain }))]} error={form.field('site_id')} />
    <div class="grid justify-items-start gap-2">
      <TextArea class="w-full" label={t('certificate')} help={t('certificateHelp')} bind:value={certificate} rows={5} mono placeholder="-----BEGIN CERTIFICATE-----" autocomplete="off" spellcheck={false} required error={form.field('certificate_pem')} />
      {@render picker('certificate_pem', t('certificate'))}
    </div>
    <div class="grid justify-items-start gap-2">
      <TextArea class="w-full" label={t('key')} help={t('keyHelp')} bind:value={key} rows={4} mono placeholder="-----BEGIN PRIVATE KEY-----" autocomplete="off" spellcheck={false} required error={form.field('key_pem')} />
      {@render picker('key_pem', t('key'))}
    </div>
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('submit')} busy={form.busy} />
  {/snippet}
</Dialog>
