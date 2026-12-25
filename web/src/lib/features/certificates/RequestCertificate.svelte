<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { isDomain } from '#lib/features/sites/draft.ts';
  import { sitesOptions } from '#lib/features/sites/queries.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { allowed, can } from '#lib/session.svelte.ts';
  import { attempt } from '#lib/attempt.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextArea from '#lib/ui/TextArea.svelte';
  import { dnsAccountsOptions, parseDomains, providerTitle, siteDomains } from './certificate.ts';
  import DnsCheck from './DnsCheck.svelte';

  const t = messages('certificates.request', {
    title: 'Request a certificate', site: 'Site', siteHelp: 'Its domains are filled in, and the site uses the certificate as soon as it is there.', noSite: 'No site, only store it', choose: 'Choose a site', needSite: 'Choose the site this certificate is for.',
    domains: 'Domains', domainsHelp: 'One per line. A wildcard such as *.example.com needs the DNS check.', noDomains: 'Enter at least one domain.', badDomain: '{domain} is not a valid domain.',
    how: 'How do you prove that the domains are yours?', http: 'Web check', httpText: 'Let’s Encrypt opens a page on every domain. All of them have to point to this server already.',
    dns: 'DNS check', dnsText: 'The panel adds a DNS record through your provider. Works before the domain points here, behind a proxy and for wildcards.', dnsAdmins: 'Only admins can use DNS accounts.',
    account: 'DNS account', noAccounts: 'There is no DNS account yet.', addAccount: 'Add one', noAccount: 'Choose a DNS account.', wildcard: 'A wildcard needs the DNS check.', submit: 'Request certificate', cancel: 'Cancel',
  });
  let { site: wanted = 0, onclose }: { site?: number | undefined; onclose: () => void } = $props();
  const canDns = allowed('listDnsAccounts');
  const sites = createQuery(() => sitesOptions());
  const accounts = createQuery(() => ({ ...dnsAccountsOptions(), enabled: canDns }));
  // svelte-ignore state_referenced_locally
  let siteId = $state(wanted);
  let text = $state('');
  let challenge = $state<'http-01' | 'dns-01'>('http-01');
  let accountId = $state(0);
  const domains = $derived(parseDomains(text));

  async function fillIn(id: number) {
    if (id) await attempt(async () => (text = siteDomains((await ok(api.GET('/sites/{site_id}', { params: { path: { site_id: id } } }))).config).join('\n')));
  }
  // svelte-ignore state_referenced_locally
  void fillIn(wanted);
  const form = new Form(async () => {
    const bad = domains.find((domain) => !isDomain(domain));
    if (!form.check({
      site_id: !siteId && !can('admin') && t('needSite'),
      domains: (!domains.length && t('noDomains')) || (bad && t('badDomain', { domain: bad })),
      challenge: challenge === 'http-01' && domains.some((domain) => domain.startsWith('*.')) && t('wildcard'),
      dns_account_id: challenge === 'dns-01' && !accountId && t('noAccount'),
    })) return;
    await startJob(ok(api.POST('/certificates', { body: { domains, challenge, ...(siteId && { site_id: siteId }), ...(challenge === 'dns-01' && { dns_account_id: accountId }) } })));
    onclose();
  }, ['site_id', 'domains', 'challenge', 'dns_account_id']);
</script>

<Dialog title={t('title')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <Select label={t('site')} help={t('siteHelp')} bind:value={siteId} onchange={(event) => fillIn(Number(event.currentTarget.value))} error={form.field('site_id')}
      options={[{ value: 0, label: can('admin') ? t('noSite') : t('choose') }, ...(sites.data ?? []).map((site) => ({ value: site.id, label: site.domain }))]} />
    <TextArea label={t('domains')} help={t('domainsHelp')} bind:value={text} mono autocapitalize="off" autocomplete="off" spellcheck={false} required error={form.field('domains')} />
    <fieldset>
      <legend class="label">{t('how')}</legend>
      <div class="grid gap-2 sm:grid-cols-2">
        <label class="choice"><input type="radio" class="checkbox mt-0.5" name="challenge" value="http-01" bind:group={challenge} aria-describedby="http-text" /><span class="min-w-0"><span class="block text-[13px] font-medium">{t('http')}</span><span id="http-text" class="help mt-0 block">{t('httpText')}</span></span></label>
        <label class="choice"><input type="radio" class="checkbox mt-0.5" name="challenge" value="dns-01" bind:group={challenge} disabled={!canDns} aria-describedby="dns-text" /><span class="min-w-0"><span class="block text-[13px] font-medium">{t('dns')}</span><span id="dns-text" class="help mt-0 block">{canDns ? t('dnsText') : t('dnsAdmins')}</span></span></label>
      </div>
      {#if form.field('challenge')}<p class="mt-1 text-xs text-danger" role="alert">{form.field('challenge')}</p>{/if}
    </fieldset>
    {#if challenge === 'http-01'}
      <DnsCheck {domains} />
    {:else if accounts.data?.length}
      <Select label={t('account')} bind:value={accountId} options={[{ value: 0, label: t('noAccount'), disabled: true }, ...accounts.data.map(({ id, name, provider }) => ({ value: id, label: `${name} (${providerTitle(provider)})` }))]} required error={form.field('dns_account_id')} />
    {:else if accounts.data}
      <Notice type="warning">{t('noAccounts')} <a class="link" href="/certificates/dns-accounts">{t('addAccount')}</a></Notice>
    {/if}
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('submit')} busy={form.busy} />
  {/snippet}
</Dialog>
