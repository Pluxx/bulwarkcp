<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed, passkeysUsable, refreshSession, session } from '#lib/session.svelte.ts';
  import { toast, toastError } from '#lib/toast.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import PasswordField from '#lib/ui/PasswordField.svelte';
  import SecretOnce from '#lib/ui/SecretOnce.svelte';
  import State from '#lib/ui/State.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import Time from '#lib/ui/Time.svelte';
  import AuthenticatorSetup from './AuthenticatorSetup.svelte';
  import { allowedPassword } from '#lib/features/auth/password.ts';
  import { addPasskey } from './passkeys.ts';
  import Section from '#lib/ui/Section.svelte';

  const t = messages('account.security', {
    password: 'Password', passwordText: 'Changing it signs out all your other sessions.', current: 'Current password', next: 'New password', nextHelp: 'At least 12 characters, with an upper and a lower case letter, a digit and a special character such as $.', short: 'Use at least 12 characters, with an upper and a lower case letter, a digit and a special character such as $.', change: 'Change password', changed: 'Password changed',
    tokens: 'Also delete your API token|Also delete your {count} API tokens', tokensHelp: 'Whoever made one with the old password loses access. Programs that use a token need a new one.', changedTokens: 'Password changed, one API token deleted|Password changed, {count} API tokens deleted',
    app: 'Authenticator app', appText: 'A 6-digit code after the password.', setUp: 'Set up', turnOff: 'Turn off', appOn: 'On', appOff: 'Off',
    offTitle: 'Turn off the authenticator app?', offBody: 'Codes from the app stop working, also the recovery codes. You then sign in with a passkey or, if you have none, with only the password.', offDone: 'Authenticator app turned off',
    recovery: 'New recovery codes', recoveryTitle: 'Create new recovery codes?', recoveryBody: 'The old codes stop working at once.', recoveryDialog: 'Recovery codes', recoveryNote: 'Each works once if you lose your device. Keep them outside this computer.', close: 'Done',
    passkeys: 'Passkeys', passkeysText: 'Sign in with fingerprint, face, PIN or a security key.', add: 'Add passkey', name: 'Name', nameHelp: 'So you recognise it later, e.g. “Laptop”.', noName: 'Enter a name.', added: 'Passkey added', create: 'Create passkey', cancel: 'Cancel',
    none: 'No passkeys yet', used: 'Last used', remove: 'Remove {name}', removeTitle: 'Remove the passkey “{name}”?', removeBody: 'It can no longer be used to sign in to this panel.', removeAction: 'Remove passkey', removed: 'Passkey removed',
    noPasskeys: 'Passkeys need a domain name with HTTPS. This panel is open by IP address, or the browser is too old.',
  });
  const passkeys = createQuery(() => ({ queryKey: keys.account.passkeys, queryFn: () => ok(api.GET('/account/passkeys')) }));
  const tokens = createQuery(() => ({ queryKey: keys.account.tokens, queryFn: () => ok(api.GET('/account/tokens')), enabled: allowed('listTokens') }));
  const tokenCount = $derived(tokens.data?.length ?? 0);
  let deleteTokens = $state(true);
  let dialog = $state<'app' | 'passkey' | 'codes'>();
  let codes = $state.raw<string[]>([]);
  let current = $state('');
  let next = $state('');
  let name = $state('');

  const changed = () => Promise.all([refreshSession(), queryClient.invalidateQueries({ queryKey: keys.account.all })]);

  const password = new Form(async () => {
    if (!password.check({ new: !allowedPassword(next) && t('short') })) return;
    const deleted = deleteTokens ? tokenCount : 0;
    await ok(api.PUT('/account/password', { body: { current, new: next, delete_tokens: deleteTokens } }));
    current = next = '';
    deleteTokens = true;
    await changed();
    toast(deleted ? t('changedTokens', { count: deleted }) : t('changed'), { type: 'success' });
  }, ['current', 'new']);

  const create = new Form(async () => {
    if (!create.check({ name: !name.trim() && t('noName') })) return;
    await addPasskey(name.trim());
    dialog = undefined;
    name = '';
    await changed();
    toast(t('added'), { type: 'success' });
  }, ['name']);

  async function turnOff() {
    if (!(await confirmAction({ title: t('offTitle'), body: t('offBody'), action: t('turnOff'), danger: true }))) return;
    try {
      await ok(api.DELETE('/account/totp'));
      await changed();
      toast(t('offDone'), { type: 'success' });
    } catch (error) {
      toastError(error);
    }
  }
  async function newCodes() {
    if (!(await confirmAction({ title: t('recoveryTitle'), body: t('recoveryBody'), action: t('recovery') }))) return;
    try {
      codes = (await ok(api.POST('/account/recovery-codes'))).codes;
      dialog = 'codes';
    } catch (error) {
      toastError(error);
    }
  }
  async function remove(passkey: Schemas['Passkey']) {
    if (!(await confirmAction({ title: t('removeTitle', { name: passkey.name }), body: t('removeBody'), action: t('removeAction'), danger: true }))) return;
    try {
      await ok(api.DELETE('/account/passkeys/{id}', { params: { path: { id: passkey.id } } }));
      await changed();
      toast(t('removed'), { type: 'success' });
    } catch (error) {
      toastError(error);
    }
  }
</script>

<Section title={t('password')} text={t('passwordText')}>
  <form class="grid max-w-sm gap-4 p-4" novalidate onsubmit={password.submit}>
    {#if password.message}<Notice type="error">{password.message}</Notice>{/if}
    <input type="hidden" autocomplete="username" value={session.user?.email} />
    <PasswordField label={t('current')} name="current" autocomplete="current-password" bind:value={current} error={password.field('current')} />
    <PasswordField label={t('next')} name="new" autocomplete="new-password" bind:value={next} help={t('nextHelp')} error={password.field('new')} />
    {#if tokenCount}<Checkbox label={t('tokens', { count: tokenCount })} help={t('tokensHelp')} bind:checked={deleteTokens} />{/if}
    <div><SubmitButton label={t('change')} busy={password.busy} /></div>
  </form>
</Section>

<Section title={t('app')} text={t('appText')}>
  <div class="flex flex-wrap items-center gap-2 p-4">
    <State state={session.user?.totp ? 'enabled' : 'disabled'} label={session.user?.totp ? t('appOn') : t('appOff')} />
    <span class="flex-1"></span>
    {#if session.user?.totp}
      <button type="button" class="btn" onclick={newCodes}>{t('recovery')}</button>
      <button type="button" class="btn" onclick={turnOff}>{t('turnOff')}</button>
    {:else}
      <button type="button" class="btn" onclick={() => (dialog = 'app')}>{t('setUp')}</button>
    {/if}
  </div>
</Section>

<Section title={t('passkeys')} text={t('passkeysText')}>
  {#snippet actions()}
    {#if passkeysUsable()}<button type="button" class="btn btn-sm" onclick={() => (dialog = 'passkey')}><Icon name="plus" />{t('add')}</button>{/if}
  {/snippet}
  {#if !passkeysUsable()}<p class="px-4 py-3 text-[13px] text-muted">{t('noPasskeys')}</p>{/if}
  <Load query={passkeys} rows={2}>
    {#snippet children(list)}
      {#if list.length === 0 && passkeysUsable()}<EmptyState icon="fingerprint" title={t('none')} />{/if}
      <ul class="divide-y divide-border">
        {#each list as passkey (passkey.id)}
          <li class="flex items-center gap-3 px-4 py-2">
            <Icon name="fingerprint" class="text-muted" />
            <div class="min-w-0 flex-1"><p class="truncate text-[13px] font-medium">{passkey.name}</p><p class="text-xs text-subtle">{t('used')}: <Time at={passkey.last_used_at} /></p></div>
            <button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('remove', { name: passkey.name })} title={t('remove', { name: passkey.name })} onclick={() => remove(passkey)}><Icon name="trash" /></button>
          </li>
        {/each}
      </ul>
    {/snippet}
  </Load>
</Section>

{#if dialog === 'app'}
  <Dialog title={t('app')} onclose={() => { dialog = undefined; void changed(); }}>
    <AuthenticatorSetup ondone={() => { dialog = undefined; void changed(); }} />
  </Dialog>
{:else if dialog === 'codes'}
  <Dialog title={t('recoveryDialog')} onclose={() => (dialog = undefined)}>
    <SecretOnce label={t('recoveryDialog')} value={codes} note={t('recoveryNote')} file="bulwarkcp-recovery-codes.txt" />
    {#snippet footer()}<button type="button" class="btn" onclick={() => (dialog = undefined)}>{t('close')}</button>{/snippet}
  </Dialog>
{:else if dialog === 'passkey'}
  <Dialog title={t('add')} size="sm" onclose={() => (dialog = undefined)} onsubmit={create.submit} busy={create.busy}>
    <div class="grid gap-4">
      {#if create.message}<Notice type="error">{create.message}</Notice>{/if}
      <TextField label={t('name')} bind:value={name} help={t('nameHelp')} maxlength={60} required autocomplete="off" error={create.field('name')} />
    </div>
    {#snippet footer()}
      <button type="button" class="btn" onclick={() => (dialog = undefined)}>{t('cancel')}</button>
      <SubmitButton label={t('create')} busy={create.busy} />
    {/snippet}
  </Dialog>
{/if}
