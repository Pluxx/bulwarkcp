<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { date } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import PasswordField from '#lib/ui/PasswordField.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { certificatesOptions, dnsAccountsOptions, PROVIDERS, providerTitle, type Provider } from './certificate.ts';

  type Account = Schemas['DnsAccount'];
  const t = messages('certificates.accounts', {
    label: 'DNS accounts', add: 'Add DNS account', intro: 'With a DNS account the panel can prove that a domain is yours by adding a DNS record. Certificates renew through it.', none: 'No DNS accounts', noneText: 'You need one for wildcards and for domains behind a proxy such as Cloudflare.',
    name: 'Name', nameHelp: 'To tell your accounts apart.', noName: 'Enter a name.', provider: 'Provider', created: 'Added', used: 'Certificates', actions: 'Actions', remove: 'Delete {name}', cancel: 'Cancel', added: 'DNS account added', removed: 'DNS account deleted',
    token: 'API token', access_key_id: 'Access key ID', secret_access_key: 'Secret access key', endpoint: 'Region', application_key: 'Application key', application_secret: 'Application secret', consumer_key: 'Consumer key', missing: 'Fill in this field.',
    rights: 'Create a key that may only edit DNS records. It is stored encrypted and never shown again.', removeTitle: 'Delete the DNS account {name}?', removeBody: 'Its key is deleted here. Revoke it at the provider too.', removeAction: 'Delete account', inUse: '{name} is in use', inUseText: 'Certificates renew through it: {names}. Request them another way first.',
  });
  const query = createQuery(() => dnsAccountsOptions());
  const certificates = createQuery(() => certificatesOptions());
  const usedBy = (account: Account) => (certificates.data ?? []).filter((certificate) => certificate.dns_account_id === account.id);
  let open = $state(false);
  let name = $state('');
  let provider = $state<Provider>('cloudflare');
  let credentials = $state<Record<string, string>>({});
  const fields = $derived(PROVIDERS[provider].fields);

  function start(next: Provider) {
    credentials = Object.fromEntries(PROVIDERS[next].fields.map((field) => [field.name, field.options?.[0] ?? '']));
  }
  const refresh = () => queryClient.invalidateQueries({ queryKey: keys.dnsAccounts });
  function close() {
    open = false;
    name = '';
    credentials = {};
  }
  const form = new Form(async () => {
    if (!form.check({ name: !name.trim() && t('noName'), ...Object.fromEntries(fields.map((field) => [field.name, !credentials[field.name]?.trim() && t('missing')])) })) return;
    await ok(api.POST('/dns-accounts', { body: { name: name.trim(), provider, credentials: Object.fromEntries(fields.map((field) => [field.name, credentials[field.name]!.trim()])) } }));
    await refresh();
    toast(t('added'), { type: 'success' });
    close();
  }, ['name', 'provider']);

  async function remove(account: Account) {
    const names = usedBy(account).map((certificate) => certificate.name);
    if (names.length) return toast(t('inUse', { name: account.name }), { type: 'warning', detail: t('inUseText', { names: names.join(', ') }) });
    if (!(await confirmAction({ title: t('removeTitle', { name: account.name }), body: t('removeBody'), action: t('removeAction'), danger: true }))) return;
    await attempt(async () => {
      await ok(api.DELETE('/dns-accounts/{id}', { params: { path: { id: account.id } } }));
      await refresh();
      toast(t('removed'), { type: 'success' });
    });
  }
  const columns: Column<Account>[] = [
    { key: 'name', label: t('name'), value: (x) => x.name },
    { key: 'provider', label: t('provider'), value: (x) => providerTitle(x.provider) },
    { key: 'used', label: t('used'), value: (x) => usedBy(x).length, num: true, from: 'sm' },
    { key: 'created', label: t('created'), value: (x) => x.created_at, cell: created, from: 'md' },
    { key: 'actions', label: t('actions'), quiet: true, num: true, cell: actions },
  ];
</script>

{#snippet created(account: Account)}{date(account.created_at)}{/snippet}
{#snippet actions(account: Account)}<button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('remove', { name: account.name })} title={t('remove', { name: account.name })} onclick={() => remove(account)}><Icon name="trash" /></button>{/snippet}

<p class="max-w-prose text-[13px] text-muted">{t('intro')}</p>
<Load {query} rows={3}>
  {#snippet children(accounts)}
    <Table label={t('label')} rows={accounts} {columns} key={(x) => x.id}>
      {#snippet toolbar()}<button type="button" class="btn btn-sm btn-primary" onclick={() => ((open = true), start(provider))}><Icon name="plus" />{t('add')}</button>{/snippet}
      {#snippet empty()}<EmptyState icon="key" title={t('none')} text={t('noneText')} />{/snippet}
    </Table>
  {/snippet}
</Load>

{#if open}
  <Dialog title={t('add')} size="sm" onclose={close} onsubmit={form.submit} busy={form.busy}>
    <div class="grid gap-4">
      {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
      <Select label={t('provider')} bind:value={provider} onchange={(event) => start(event.currentTarget.value as Provider)} options={Object.entries(PROVIDERS).map(([value, { title }]) => ({ value: value as Provider, label: title }))} error={form.field('provider')} />
      <TextField label={t('name')} help={t('nameHelp')} bind:value={name} maxlength={60} autocomplete="off" required error={form.field('name')} />
      {#each fields as field (field.name)}
        {const label = $derived(t(field.name as 'token'))}
        {#if field.options}
          <Select {label} bind:value={credentials[field.name]!} options={field.options.map((value) => ({ value, label: value }))} />
        {:else if field.secret}
          <PasswordField {label} name="dns-{field.name}" autocomplete="off" bind:value={credentials[field.name]!} error={form.field(field.name)} />
        {:else}
          <TextField {label} bind:value={credentials[field.name]!} mono autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field(field.name)} />
        {/if}
      {/each}
      <p class="text-xs text-muted">{t('rights')}</p>
    </div>
    {#snippet footer()}
      <button type="button" class="btn" onclick={close}>{t('cancel')}</button>
      <SubmitButton label={t('add')} busy={form.busy} />
    {/snippet}
  </Dialog>
{/if}
