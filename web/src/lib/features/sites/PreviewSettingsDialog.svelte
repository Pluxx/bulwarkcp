<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { cleanDomain, isDomain } from './draft.ts';
  import DnsRecords from './DnsRecords.svelte';
  import { newPreviews, previewProblems, RANGES, withPreviews } from './previews.ts';
  import { mainDomain, openSite } from './site.ts';

  const t = messages('sites.previewSettings', {
    title: 'Previews of branches', enabled: 'Deploy every pushed branch', enabledHelp: 'Needs the webhook. When this is off, you can still deploy a branch by hand.', bots: 'Branches of Dependabot and Renovate get no preview by themselves. Deploy one by hand once you have looked at the change.', domain: 'Domain of the previews', domainHelp: 'Each branch gets a name below it, such as fix-menu.{domain}.', databases: 'Copy the databases of the site', databasesHelp: 'The copies hold the real data of the site, also personal data. A password protects every preview.',
    keep: 'Delete after (days)', keepHelp: 'Counted from the last push.', max: 'Previews at the same time', maxHelp: 'Each one needs disk space.', save: 'Save', cancel: 'Cancel', saved: 'Preview settings saved',
  });
  let { git, onclose }: { git: Schemas['GitDeploy']; onclose: () => void } = $props();
  const site = openSite()();
  // The dialog lives as long as its question.
  // svelte-ignore state_referenced_locally
  let draft = $state(git.previews?.domain ? { ...git.previews } : newPreviews(mainDomain(site)));
  const domain = $derived(cleanDomain(draft.domain));

  const form = new Form(async () => {
    if (!form.check(previewProblems(draft))) return;
    const saved = await ok(api.PUT('/sites/{site_id}/git', { params: { path: { site_id: site.id } }, body: withPreviews(git, draft) }));
    queryClient.setQueryData(keys.sites.sub(site.id, 'git'), saved);
    toast(t('saved'), { type: 'success' });
    onclose();
  }, ['previews.domain', 'previews.keep_days', 'previews.max']);
</script>

<Dialog title={t('title')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <Checkbox label={t('enabled')} help={`${t('enabledHelp')} ${t('bots')}`} bind:checked={draft.enabled} />
    <TextField label={t('domain')} help={t('domainHelp', { domain: domain || 'preview.example.com' })} bind:value={draft.domain} mono maxlength={200} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('previews.domain')} />
    {#if isDomain(domain) && !domain.startsWith('*.')}<DnsRecords names={[`*.${domain}`]} />{/if}
    <div class="grid gap-4 sm:grid-cols-2">
      <TextField label={t('keep')} help={t('keepHelp')} type="number" min={RANGES.keep_days[0]} max={RANGES.keep_days[1]} step="1" bind:value={draft.keep_days} error={form.field('previews.keep_days')} />
      <TextField label={t('max')} help={t('maxHelp')} type="number" min={RANGES.max[0]} max={RANGES.max[1]} step="1" bind:value={draft.max} error={form.field('previews.max')} />
    </div>
    <Checkbox label={t('databases')} help={t('databasesHelp')} bind:checked={draft.databases} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('save')} busy={form.busy} />
  {/snippet}
</Dialog>
