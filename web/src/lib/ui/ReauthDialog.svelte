<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { reauth } from '#lib/reauth.svelte.ts';
  import { passkeysUsable, session, setSession } from '#lib/session.svelte.ts';
  import { usePasskey } from '#lib/webauthn.ts';
  import Dialog from './Dialog.svelte';
  import Icon from './Icon.svelte';
  import Notice from './Notice.svelte';
  import PasswordField from './PasswordField.svelte';
  import SubmitButton from './SubmitButton.svelte';
  import TextField from './TextField.svelte';

  const t = messages('reauth', {
    title: 'Confirm it’s you',
    why: 'This action needs a fresh confirmation. It then holds for 10 minutes.',
    password: 'Password',
    code: 'Code from your authenticator app',
    passkey: 'Use a passkey',
    unusable: 'This account confirms with its passkey, which does not work here. Open the panel by its domain name or through “localhost”, in a current browser.',
    cancel: 'Cancel',
    confirm: 'Confirm',
  });
  const hasCode = $derived(session.user?.totp ?? false);
  const hasPasskey = $derived((session.user?.passkeys ?? 0) > 0);
  // The password alone is only enough for an account without a second factor.
  const typed = $derived(hasCode || !hasPasskey);
  let password = $state('');
  let code = $state('');

  const form = new Form(async () => {
    setSession(await ok(api.POST('/reauth', { body: hasCode ? { code: code.replace(/\s/g, '') } : { password } })));
    reauth.finish(true);
  }, ['password', 'code']);
  const passkey = new Form(async () => {
    const { options } = await ok(api.POST('/reauth/passkey/begin'));
    setSession(await ok(api.POST('/reauth/passkey/finish', { body: { response: await usePasskey(options) } })));
    reauth.finish(true);
  });
  const problem = $derived(form.message ?? passkey.message);
</script>

<Dialog title={t('title')} size="sm" disposable onclose={() => reauth.finish(false)} onsubmit={form.submit}>
  <div class="grid gap-4">
    <p class="text-[13px] text-muted">{t('why')}</p>
    {#if problem}<Notice type="error">{problem}</Notice>{/if}
    {#if hasPasskey && passkeysUsable()}
      <button type="button" class="btn w-full" data-autofocus onclick={() => passkey.submit()}><Icon name="fingerprint" />{t('passkey')}</button>
    {:else if !typed}
      <Notice type="warning">{t('unusable')}</Notice>
    {/if}
    {#if hasCode}
      <TextField label={t('code')} bind:value={code} mono inputmode="numeric" autocomplete="one-time-code" required error={form.field('code')} />
    {:else if typed}
      <PasswordField label={t('password')} bind:value={password} autocomplete="current-password" error={form.field('password')} />
    {/if}
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={() => reauth.finish(false)}>{t('cancel')}</button>
    {#if typed}<SubmitButton label={t('confirm')} busy={form.busy} />{/if}
  {/snippet}
</Dialog>
