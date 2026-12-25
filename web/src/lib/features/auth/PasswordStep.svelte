<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { passkeysUsable, setSession } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import PasswordField from '#lib/ui/PasswordField.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import AuthCard from './AuthCard.svelte';
  import { loginWithPasskey } from './passkey.ts';

  const t = messages('auth.password', {
    title: 'Sign in', email: 'Email', password: 'Password', submit: 'Sign in', passkey: 'Sign in with a passkey', or: 'or',
    noEmail: 'Enter your email address.', noPassword: 'Enter your password.',
  });
  let email = $state('');
  let password = $state('');
  const form = new Form(async () => {
    if (!form.check({ email: !email.trim() && t('noEmail'), password: !password && t('noPassword') })) return;
    setSession(await ok(api.POST('/login', { body: { email: email.trim(), password } })));
  }, ['email', 'password']);
  const passkey = new Form(loginWithPasskey);
  const problem = $derived(form.message ?? passkey.message);
</script>

<AuthCard title={t('title')}>
  <form class="grid gap-4" novalidate onsubmit={form.submit}>
    {#if problem}<Notice type="error">{problem}</Notice>{/if}
    <TextField label={t('email')} name="email" type="email" autocomplete="username" autocapitalize="off" spellcheck={false} required bind:value={email} error={form.field('email')} />
    <PasswordField label={t('password')} autocomplete="current-password" bind:value={password} error={form.field('password')} />
    <SubmitButton label={t('submit')} busy={form.busy} class="h-10 w-full" />
  </form>
  {#if passkeysUsable()}
    <div class="my-3 flex items-center gap-3 text-xs text-subtle"><span class="h-px flex-1 bg-border"></span>{t('or')}<span class="h-px flex-1 bg-border"></span></div>
    <button type="button" class="btn h-10 w-full" onclick={() => passkey.submit()}><Icon name="fingerprint" />{t('passkey')}</button>
  {/if}
</AuthCard>
