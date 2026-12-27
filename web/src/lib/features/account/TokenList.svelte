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
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SecretOnce from '#lib/ui/SecretOnce.svelte';
  import Select from '#lib/ui/Select.svelte';
  import State from '#lib/ui/State.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import Time from '#lib/ui/Time.svelte';

  type Token = Schemas['ApiToken'];
  const t = messages('account.tokens', {
    label: 'API tokens', create: 'Create token', name: 'Name', nameHelp: 'What uses the token, e.g. “Deploy script”.', noName: 'Enter a name.', readOnly: 'Read only', readOnlyHelp: 'The token can look at everything you can, but change nothing.',
    valid: 'Valid for', days: 'one day|{count} days', access: 'Access', full: 'Like you', expires: 'Expires', used: 'Last used', actions: 'Actions', remove: 'Delete {name}',
    none: 'No API tokens', noneText: 'Tokens let scripts and the command line use the API with your rights.', cancel: 'Cancel', done: 'Done', new: 'New token',
    removeTitle: 'Delete the token “{name}”?', removeBody: 'Whatever uses it loses access at once.', removeAction: 'Delete token', removed: 'Token deleted',
  });
  const query = createQuery(() => ({ queryKey: keys.account.tokens, queryFn: () => ok(api.GET('/account/tokens')) }));
  let open = $state(false);
  let secret = $state('');
  let name = $state('');
  let readOnly = $state(true);
  let days = $state(90);

  const refresh = () => queryClient.invalidateQueries({ queryKey: keys.account.tokens });
  const form = new Form(async () => {
    if (!form.check({ name: !name.trim() && t('noName') })) return;
    secret = (await ok(api.POST('/account/tokens', { body: { name: name.trim(), read_only: readOnly, days } }))).token;
    await refresh();
  }, ['name', 'days']);
  function close() {
    open = false;
    secret = name = '';
  }
  async function remove(token: Token) {
    if (!(await confirmAction({ title: t('removeTitle', { name: token.name }), body: t('removeBody'), action: t('removeAction'), danger: true }))) return;
    await attempt(async () => {
      await ok(api.DELETE('/account/tokens/{id}', { params: { path: { id: token.id } } }));
      await refresh();
      toast(t('removed'), { type: 'success' });
    });
  }
  const columns: Column<Token>[] = [
    { key: 'name', label: t('name'), value: (x) => x.name },
    { key: 'access', label: t('access'), value: (x) => (x.read_only ? t('readOnly') : t('full')), from: 'sm' },
    { key: 'expires', label: t('expires'), value: (x) => x.expires_at, cell: expires },
    { key: 'used', label: t('used'), value: (x) => x.last_used_at, cell: used, from: 'md' },
    { key: 'actions', label: t('actions'), quiet: true, cell: actions, num: true },
  ];
</script>

{#snippet expires(token: Token)}{#if token.expires_at * 1000 < Date.now()}<State state="expired" />{:else}{date(token.expires_at)}{/if}{/snippet}
{#snippet used(token: Token)}<Time at={token.last_used_at} />{/snippet}
{#snippet actions(token: Token)}<button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('remove', { name: token.name })} title={t('remove', { name: token.name })} onclick={() => remove(token)}><Icon name="trash" /></button>{/snippet}

<Load {query}>
  {#snippet children(rows)}
    <Table label={t('label')} {rows} {columns} key={(x) => x.id}>
      {#snippet toolbar()}<button type="button" class="btn btn-sm btn-primary" onclick={() => (open = true)}><Icon name="plus" />{t('create')}</button>{/snippet}
      {#snippet empty()}<EmptyState icon="key" title={t('none')} text={t('noneText')} />{/snippet}
    </Table>
  {/snippet}
</Load>

{#if open && secret}
  <Dialog title={t('new')} onclose={close}>
    <SecretOnce label={name} value={secret} />
    {#snippet footer()}<button type="button" class="btn" onclick={close}>{t('done')}</button>{/snippet}
  </Dialog>
{:else if open}
  <Dialog title={t('create')} size="sm" onclose={close} onsubmit={form.submit} busy={form.busy}>
    <div class="grid gap-4">
      {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
      <TextField label={t('name')} bind:value={name} help={t('nameHelp')} maxlength={60} autocomplete="off" required error={form.field('name')} />
      <Select label={t('valid')} bind:value={days} options={[7, 30, 90, 365].map((value) => ({ value, label: t('days', { count: value }) }))} error={form.field('days')} />
      <Checkbox label={t('readOnly')} help={t('readOnlyHelp')} bind:checked={readOnly} />
    </div>
    {#snippet footer()}
      <button type="button" class="btn" onclick={close}>{t('cancel')}</button>
      <SubmitButton label={t('create')} busy={form.busy} />
    {/snippet}
  </Dialog>
{/if}
