<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { allowedPassword } from '#lib/features/auth/password.ts';
  import AuthCard from '#lib/features/auth/AuthCard.svelte';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { session, startClean } from '#lib/session.svelte.ts';
  import Notice from '#lib/ui/Notice.svelte';
  import PasswordField from '#lib/ui/PasswordField.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';

  const t = messages('auth.setup', {
    title: 'Create your account', text: 'This link works once.', name: 'Name', email: 'Email', password: 'Password',
    passwordHelp: 'At least 12 characters, with an upper and a lower case letter, a digit and a special character such as $.', submit: 'Create account',
    noName: 'Enter your name.', noEmail: 'Enter an email address.', short: 'Use at least 12 characters, with an upper and a lower case letter, a digit and a special character such as $.',
    noLink: 'Open the setup link', noLinkText: 'The installer printed a one-time link. Open it in this browser to create the first account.', newLink: 'Lost it? Create a new one on the server:',
    invited: 'Your invitation link is incomplete. Ask the person who invited you for a new one.', signIn: 'Sign in',
  });
  // The token stays in the fragment, so it never reaches a server log. Nothing keeps it after this page.
  let token = $state(location.hash.slice(1));
  let name = $state('');
  let email = $state('');
  let password = $state('');
  const form = new Form(async () => {
    if (!form.check({ name: !name.trim() && t('noName'), email: !/^\S+@\S+$/.test(email.trim()) && t('noEmail'), password: !allowedPassword(password) && t('short') })) return;
    await ok(api.POST('/setup', { body: { token, name: name.trim(), email: email.trim(), password } }));
    await startClean('/'); // a new account, perhaps in the browser of somebody else
  }, ['name', 'email', 'password']);
</script>

<!-- A link pasted into this open page changes only the fragment, which loads nothing. -->
<svelte:window onhashchange={() => (token = location.hash.slice(1))} />
{#if token}
  <AuthCard title={t('title')} text={t('text')}>
    <form class="grid gap-4" novalidate onsubmit={form.submit}>
      {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
      <TextField label={t('name')} name="name" autocomplete="name" required bind:value={name} error={form.field('name')} />
      <TextField label={t('email')} name="email" type="email" autocomplete="username" autocapitalize="off" required bind:value={email} error={form.field('email')} />
      <PasswordField label={t('password')} autocomplete="new-password" bind:value={password} help={t('passwordHelp')} error={form.field('password')} />
      <SubmitButton label={t('submit')} busy={form.busy} class="h-10 w-full" />
    </form>
  </AuthCard>
{:else if session.info?.state === 'setup'}
  <AuthCard title={t('noLink')} text={t('noLinkText')}>
    <p class="text-[13px] text-muted">{t('newLink')}</p>
    <pre class="mt-2 overflow-x-auto rounded-md border border-border bg-surface-2 px-3 py-2 text-[13px]">sudo bulwarkcp setup-link</pre>
  </AuthCard>
{:else}
  <AuthCard title={t('noLink')} text={t('invited')}><a class="btn" href="/login">{t('signIn')}</a></AuthCard>
{/if}
