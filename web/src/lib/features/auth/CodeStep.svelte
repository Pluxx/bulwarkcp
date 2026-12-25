<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { logout, passkeysUsable, session, setSession } from '#lib/session.svelte.ts';
  import { toastError } from '#lib/toast.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import AuthCard from './AuthCard.svelte';
  import { loginWithPasskey } from './passkey.ts';

  const t = messages('auth.code', {
    title: 'Second step', text: 'Confirm that it’s you with your second factor.', code: 'Code from your authenticator app', recovery: 'Recovery code',
    recoveryHelp: 'Each recovery code works once.', submit: 'Verify', passkey: 'Use a passkey', useRecovery: 'Use a recovery code', useCode: 'Use the authenticator app',
    back: 'Back to sign in', none: 'Enter the code.',
  });
  const hasApp = $derived(session.user?.totp ?? true);
  const hasPasskey = $derived((session.user?.passkeys ?? 0) > 0 && passkeysUsable());
  let recovery = $state(false);
  let code = $state('');
  const byRecovery = $derived(recovery || !hasApp);

  const form = new Form(async () => {
    if (!form.check({ code: !code.trim() && t('none') })) return;
    const body = { code: code.trim() };
    setSession(await ok(byRecovery ? api.POST('/login/recovery', { body }) : api.POST('/login/totp', { body: { code: code.replace(/\s/g, '') } })));
  }, ['code']);
  const passkey = new Form(loginWithPasskey);
  const problem = $derived(form.message ?? passkey.message);
</script>

<AuthCard title={t('title')} text={t('text')}>
  <div class="grid gap-4">
    {#if problem}<Notice type="error">{problem}</Notice>{/if}
    {#if hasPasskey}<button type="button" class="btn h-10 w-full" onclick={() => passkey.submit()}><Icon name="fingerprint" />{t('passkey')}</button>{/if}
    <form class="grid gap-4" novalidate onsubmit={form.submit}>
      {#key byRecovery}
        <TextField
          label={byRecovery ? t('recovery') : t('code')} help={byRecovery ? t('recoveryHelp') : undefined} name="code" mono required
          inputmode={byRecovery ? 'text' : 'numeric'} autocomplete={byRecovery ? 'off' : 'one-time-code'} autocapitalize="off" spellcheck={false}
          bind:value={code} error={form.field('code')}
        />
      {/key}
      <SubmitButton label={t('submit')} busy={form.busy} class="h-10 w-full" />
    </form>
    {#if hasApp}
      <button type="button" class="link justify-self-start text-[13px]" onclick={() => { recovery = !recovery; code = ''; }}>{recovery ? t('useCode') : t('useRecovery')}</button>
    {/if}
  </div>
  <button type="button" class="btn btn-ghost btn-sm mt-4 -ms-2" onclick={() => void logout().catch(toastError)}><Icon name="arrow-left" />{t('back')}</button>
</AuthCard>
