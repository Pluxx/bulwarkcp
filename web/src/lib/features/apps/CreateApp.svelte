<script lang="ts">
  import { goto } from '$app/navigation';
  import { api, ok } from '#lib/api/client.ts';
  import DnsRecords from '#lib/features/sites/DnsRecords.svelte';
  import { cleanDomain, isDomain, isWildcard, suggestName } from '#lib/features/sites/draft.ts';
  import { guardLeave } from '#lib/features/sites/leave.ts';
  import LinesField from '#lib/features/sites/settings/LinesField.svelte';
  import { linesOf } from '#lib/features/sites/settings/form.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed, session } from '#lib/session.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { atField } from './actions.ts';
  import { FIELDS, inputOf, problemsOf, usesKey, type NewApp } from './app.ts';
  import AppFields from './AppFields.svelte';

  const t = messages('apps.create', {
    domains: 'Domains', domainsHelp: 'One per line, without https://. The first one is the main address.', badDomain: 'Enter a domain such as app.example.com.', name: 'Name', nameHelp: 'Lowercase letters and digits. It cannot be changed later.', nameBad: 'Use 1 to 24 lowercase letters and digits, starting with a letter.', nameTaken: 'A site with this name exists already.',
    certificate: 'Get a free certificate', certificateHelp: 'From Let’s Encrypt, renewed automatically.', wildcard: 'A wildcard needs a DNS account. Request its certificate under Certificates once the app exists.', noAuto: 'New sites get no certificate by themselves; that is switched off in the settings. You can request one under Certificates.',
    create: 'Create app', sshOnly: 'A deploy key needs the SSH address, such as git@github.com:you/shop.git.', cancel: 'Cancel', leave: 'The app is not created yet, and what you entered would be lost.',
  });
  /** `taken`: names of sites. The draft is kept outside, so that looking at another kind of site loses nothing. */
  let { draft = $bindable(), taken }: { draft: NewApp; taken: string[] } = $props();
  const domains = $derived(linesOf(draft.domains).map(cleanDomain));
  const name = $derived(draft.name ?? suggestName(domains[0] ?? '', taken));
  const wildcard = $derived(domains.some(isWildcard));
  let created = false;
  guardLeave(() => (!created && (draft.domains.trim() || draft.app.config.image.trim() || draft.app.repository.trim()) ? t('leave') : undefined));

  const form = new Form(async () => {
    const problems = problemsOf(draft.app);
    const later = draft.app.config.source === 'git' && draft.keyFirst;
    if (!form.check({
      domains: (!domains.length || !domains.every(isDomain)) && t('badDomain'),
      name: domains.length > 0 && ((!/^[a-z][a-z0-9]{0,23}$/.test(name) && t('nameBad')) || (taken.includes(name) && t('nameTaken'))),
      ...problems, ...(later && { repository: problems.repository || (!usesKey(draft.app.repository) && t('sshOnly')) }),
    })) return;
    const git = draft.app.config.source === 'git' && { repository: draft.app.repository.trim(), ref: draft.app.ref.trim(), ...(later && { start: false }) };
    const call = atField(ok(api.POST('/container-apps', { body: { name, domains, certificate: draft.certificate && !wildcard && session.info?.auto_certificates !== false, ...inputOf(draft.app), ...git } })));
    await startJob(call, { log: !later });
    created = true;
    await queryClient.invalidateQueries({ queryKey: keys.sites.all });
    await goto(`/sites/${(await call).site_id}/app`);
  }, ['domains', 'name', ...FIELDS]);
</script>

<form id="new-site" class="grid gap-4" novalidate onsubmit={form.submit}>
  {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
  <div class="card grid gap-4 p-4">
    <LinesField label={t('domains')} help={t('domainsHelp')} rows={2} required bind:value={draft.domains} error={form.field('domains')} />
    {#if domains.length && domains.every(isDomain)}<DnsRecords names={domains} />{/if}
    <TextField label={t('name')} help={t('nameHelp')} mono maxlength={24} class="max-w-md" autocomplete="off" autocapitalize="off" spellcheck={false} required bind:value={() => name, (value) => (draft.name = value)} error={form.field('name')} />
    {#if wildcard}<p class="text-[13px] text-muted">{t('wildcard')}</p>{:else if session.info?.auto_certificates === false}<p class="text-[13px] text-muted">{t('noAuto')}</p>{:else}<Checkbox label={t('certificate')} help={t('certificateHelp')} bind:checked={draft.certificate} />{/if}
  </div>
  <AppFields bind:draft={draft.app} bind:keyFirst={draft.keyFirst} error={(field) => form.field(field)} />
  <div class="flex justify-end gap-2">
    <a class="btn btn-ghost" href="/sites">{t('cancel')}</a>
    <SubmitButton label={t('create')} busy={form.busy} disabled={!allowed('createApp')} />
  </div>
</form>
