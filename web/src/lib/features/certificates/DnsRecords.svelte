<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { cleanDomain, isDomain } from '#lib/features/sites/draft.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Select from '#lib/ui/Select.svelte';
  import State from '#lib/ui/State.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import Switch from '#lib/ui/Switch.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { dnsAccountsOptions, providerTitle } from './certificate.ts';

  type Row = Schemas['DnsRecord'];
  const t = messages('certificates.records', {
    title: 'Automatic DNS', intro: 'Creates missing A and AAAA records and changes them with the address of this server. Records that lead elsewhere stay untouched.',
    here: 'Records lead to {addresses}.', unknown: 'This server has no known public address yet.',
    lookup: 'Look up the public address', lookupText: 'For home connections whose address changes. Asks Cloudflare (1.1.1.1) every 5 minutes, which sees the address of this server. Creates no new AAAA records.', lookupOn: 'The address is looked up from now on', lookupOff: 'The address is no longer looked up',
    label: 'Domains with automatic DNS', add: 'Add domain', none: 'No domains', noneText: 'Add a domain whose DNS lies at one of your DNS accounts.', needAccount: 'Add a DNS account first.',
    domain: 'Domain', domainHelp: 'One domain, such as www.example.com.', bad: 'Enter a domain such as www.example.com.', account: 'DNS account', noAccount: 'Choose a DNS account.', choose: 'Choose an account', state: 'State', leads: 'Leads to', actions: 'Actions',
    ok: 'Up to date', failed: 'Failed', pending: 'Waiting', check: 'Check {domain} again', remove: 'Stop automatic DNS for {domain}', removeTitle: 'Stop automatic DNS for {domain}?', removeBody: 'The records stay at the provider as they are.', removeAction: 'Stop', removed: 'The panel no longer keeps these records', cancel: 'Cancel',
  });
  const query = createQuery(() => ({ queryKey: keys.dnsRecords, queryFn: () => ok(api.GET('/dns-records')) }));
  const accounts = createQuery(() => dnsAccountsOptions());
  const accountName = (id: number) => accounts.data?.find((account) => account.id === id)?.name ?? '';
  const refresh = () => queryClient.invalidateQueries({ queryKey: keys.dnsRecords });
  let open = $state(false);
  let domain = $state('');
  let accountId = $state(0);

  function start() {
    domain = '';
    accountId = accounts.data?.length === 1 ? accounts.data[0]!.id : 0;
    open = true;
  }
  const form = new Form(async () => {
    const name = cleanDomain(domain);
    if (!form.check({ domain: (!isDomain(name) || name.startsWith('*.')) && t('bad'), dns_account_id: !accountId && t('noAccount') })) return;
    await startJob(ok(api.POST('/dns-records', { body: { domain: name, dns_account_id: accountId } })));
    await refresh();
    open = false;
  }, ['domain', 'dns_account_id']);

  const again = (row: Row) => attempt(() => startJob(ok(api.POST('/dns-records/{id}', { params: { path: { id: row.id } } }))));
  async function remove(row: Row) {
    if (!(await confirmAction({ title: t('removeTitle', { domain: row.domain }), body: t('removeBody'), action: t('removeAction') }))) return;
    await attempt(async () => {
      await ok(api.DELETE('/dns-records/{id}', { params: { path: { id: row.id } } }));
      await refresh();
      toast(t('removed'), { type: 'success' });
    });
  }
  const setLookup = (enabled: boolean) => attempt(async () => {
    await ok(api.PUT('/dns-records/lookup', { body: { enabled } }));
    await refresh();
    toast(t(enabled ? 'lookupOn' : 'lookupOff'), { type: 'success' });
  });
  const columns: Column<Row>[] = [
    { key: 'domain', label: t('domain'), value: (x) => x.domain, cell: name },
    { key: 'state', label: t('state'), value: (x) => x.state, cell: status },
    { key: 'leads', label: t('leads'), value: (x) => x.addresses.join(' '), cell: leads, from: 'md' },
    { key: 'account', label: t('account'), value: (x) => accountName(x.dns_account_id), from: 'sm' },
    { key: 'actions', label: t('actions'), quiet: true, num: true, cell: actions },
  ];
</script>

{#snippet name(row: Row)}
  <span class="font-mono break-all">{row.domain}</span>
  {#if row.last_error}<p class="max-w-prose text-xs whitespace-normal text-muted">{row.last_error}</p>{/if}
{/snippet}
{#snippet status(row: Row)}<State state={row.state} label={t(row.state)} />{/snippet}
{#snippet leads(row: Row)}<span class="font-mono break-all">{row.addresses.join(', ')}</span>{/snippet}
{#snippet actions(row: Row)}
  <button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('check', { domain: row.domain })} onclick={() => again(row)}><Icon name="refresh" /></button>
  <button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('remove', { domain: row.domain })} onclick={() => remove(row)}><Icon name="trash" /></button>
{/snippet}

<Section title={t('title')} text={t('intro')}>
  <Load {query} rows={3}>
    {#snippet children(data)}
      <div class="grid gap-3 border-t border-border px-4 py-3">
        <p class="text-[13px]">{data.addresses.length ? t('here', { addresses: data.addresses.join(', ') }) : t('unknown')}</p>
        <div class="flex items-start justify-between gap-3">
          <div class="max-w-prose">
            <p class="text-[13px] font-medium">{t('lookup')}</p>
            <p class="text-xs text-muted">{t('lookupText')}</p>
          </div>
          <Switch label={t('lookup')} checked={data.lookup} disabled={!allowed('setAddressLookup')} onchange={setLookup} />
        </div>
      </div>
      <Table label={t('label')} rows={data.records} {columns} key={(x) => x.id}>
        {#snippet toolbar()}<button type="button" class="btn btn-sm" disabled={!accounts.data?.length} onclick={start}><Icon name="plus" />{t('add')}</button>{/snippet}
        {#snippet empty()}<EmptyState icon="globe" title={t('none')} text={accounts.data?.length ? t('noneText') : t('needAccount')} />{/snippet}
      </Table>
    {/snippet}
  </Load>
</Section>

{#if open}
  <Dialog title={t('add')} size="sm" onclose={() => (open = false)} onsubmit={form.submit} busy={form.busy}>
    <div class="grid gap-4">
      {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
      <TextField label={t('domain')} help={t('domainHelp')} bind:value={domain} mono autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('domain')} />
      <Select label={t('account')} bind:value={accountId} options={[{ value: 0, label: t('choose') }, ...(accounts.data ?? []).map((account) => ({ value: account.id, label: `${account.name} (${providerTitle(account.provider)})` }))]} error={form.field('dns_account_id')} />
    </div>
    {#snippet footer()}
      <button type="button" class="btn" onclick={() => (open = false)}>{t('cancel')}</button>
      <SubmitButton label={t('add')} busy={form.busy} />
    {/snippet}
  </Dialog>
{/if}
