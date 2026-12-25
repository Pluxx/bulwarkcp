<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { cleanDomain, isDomain, suggestName } from './draft.ts';

  const t = messages('sites.copyDialog', {
    staging: 'Create a staging copy', clone: 'Copy as a new site', domain: 'Domain of the copy', domainHelp: 'It has to point to this server. The copy has no certificate yet; get one under Certificates afterwards.', badDomain: 'Enter a domain such as staging.example.com.', name: 'Site name', nameHelp: 'Folder and user on the server. a–z and 0–9, at most 24 characters, cannot be changed later.', badName: 'Start with a letter; use only a–z and 0–9, at most 24 characters.', taken: 'This name is in use.',
    databases: 'Copy the databases too', databasesHelp: 'The copy gets its own databases: {names}', required: 'Always copied for a staging copy, so that tests never change live data: {names}', unknown: 'Copy the databases too, if the site has any', without: 'Without its own databases, the copy keeps the access data of the original in its settings. Changes there would hit the live data.', wait: 'Copying takes time and disk space for all files. The original stays online.', create: 'Create copy', cancel: 'Cancel',
  });
  type Props = { id: number; domain: string; staging: boolean; taken: string[]; databases?: string[]; onclose: () => void };
  let { id, domain: original, staging, taken, databases, onclose }: Props = $props();
  // The dialog lives as long as its question.
  // svelte-ignore state_referenced_locally
  let domain = $state(staging ? `staging.${original.replace(/^\*\./, '')}` : '');
  let typed = $state<string>();
  const name = $derived(typed ?? suggestName(domain, taken));
  let copyDatabases = $state(true);
  const forced = $derived(staging && databases?.length !== 0);

  const form = new Form(async () => {
    const clean = cleanDomain(domain);
    if (!form.check({ domain: !isDomain(clean) && t('badDomain'), name: (!/^[a-z][a-z0-9]{0,23}$/.test(name) && t('badName')) || (taken.includes(name) && t('taken')) })) return;
    await startJob(ok(api.POST('/sites/{site_id}/clone', { params: { path: { site_id: id } }, body: { name, domain: clean, staging, databases: databases?.length !== 0 && (forced || copyDatabases) } })), { log: true });
    onclose();
  }, ['domain', 'name']);
</script>

<Dialog title={staging ? t('staging') : t('clone')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <TextField label={t('domain')} help={t('domainHelp')} bind:value={domain} maxlength={253} inputmode="url" autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('domain')} />
    <TextField label={t('name')} help={t('nameHelp')} bind:value={() => name, (value) => (typed = String(value))} mono maxlength={24} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('name')} />
    {#if databases?.length !== 0}
      {const names = $derived(databases?.join(', ') ?? '')}
      <Checkbox label={databases ? t('databases') : t('unknown')} help={databases && t(forced ? 'required' : 'databasesHelp', { names })} disabled={forced} bind:checked={() => forced || copyDatabases, (on) => (copyDatabases = on)} />
      {#if !forced && !copyDatabases}<Notice type="warning">{t('without')}</Notice>{/if}
    {/if}
    <p class="text-xs text-muted">{t('wait')}</p>
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('create')} busy={form.busy} />
  {/snippet}
</Dialog>
