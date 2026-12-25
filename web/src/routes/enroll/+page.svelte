<script lang="ts">
  import AuthCard from '#lib/features/auth/AuthCard.svelte';
  import AuthenticatorSetup from '#lib/features/account/AuthenticatorSetup.svelte';
  import { addPasskey } from '#lib/features/account/passkeys.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { logout, passkeysUsable, refreshSession } from '#lib/session.svelte.ts';
  import { toastError } from '#lib/toast.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';

  const t = messages('auth.enroll', {
    title: 'Add a second factor', text: 'The panel controls the whole server, so a password alone is not enough.',
    passkey: 'Passkey', passkeyText: 'Fingerprint, face, PIN or security key. The safest choice: it cannot be phished.', addPasskey: 'Add a passkey', name: 'First passkey',
    app: 'Authenticator app', appText: 'A 6-digit code from an app such as Aegis, 2FAS or 1Password.', useApp: 'Set up an app', logout: 'Sign out',
  });
  let app = $state(false);
  const passkey = new Form(async () => {
    await addPasskey(t('name'));
    await refreshSession();
  });
</script>

<AuthCard title={t('title')} text={t('text')} wide>
  {#if app}
    <AuthenticatorSetup ondone={() => void refreshSession()} />
  {:else}
    {#if passkey.message}<div class="mb-4"><Notice type="error">{passkey.message}</Notice></div>{/if}
    <div class="grid gap-3 sm:grid-cols-2">
      {#if passkeysUsable()}
        <section class="flex flex-col rounded-md border border-border p-4">
          <h2 class="flex items-center gap-2 text-[15px] font-semibold"><Icon name="fingerprint" />{t('passkey')}</h2>
          <p class="mt-1 mb-4 flex-1 text-[13px] text-muted">{t('passkeyText')}</p>
          <button type="button" class="btn btn-primary" onclick={() => passkey.submit()}>{t('addPasskey')}</button>
        </section>
      {/if}
      <section class="flex flex-col rounded-md border border-border p-4">
        <h2 class="flex items-center gap-2 text-[15px] font-semibold"><Icon name="smartphone" />{t('app')}</h2>
        <p class="mt-1 mb-4 flex-1 text-[13px] text-muted">{t('appText')}</p>
        <button type="button" class="btn {passkeysUsable() ? '' : 'btn-primary'}" onclick={() => (app = true)}>{t('useApp')}</button>
      </section>
    </div>
  {/if}
  {#snippet footer()}
    <button type="button" class="btn btn-ghost btn-sm" onclick={() => void logout().catch(toastError)}><Icon name="log-out" />{t('logout')}</button>
  {/snippet}
</AuthCard>
