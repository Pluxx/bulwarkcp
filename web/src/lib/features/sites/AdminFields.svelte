<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import CopyButton from '#lib/ui/CopyButton.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import PasswordField from '#lib/ui/PasswordField.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { generatePassword, type AdminSetup } from './wordpress.ts';

  const t = messages('sites.wordpress', {
    title: 'Site title', titleHelp: 'You can change it later in {app}.', user: 'Admin user name', userHelp: 'For signing in to {app}. Names such as “admin” are the first that attackers try.', email: 'Admin email', emailHelp: '{app} sends password resets and notices about the site here.',
    password: 'Admin password', passwordHelp: 'At least 12 characters. A generated one is shown once more on the next page.', generate: 'Generate password', copy: 'Copy password',
  });
  /** `error` returns the message of a field of the setup. */
  let { setup = $bindable(), app = 'WordPress', error }: { setup: AdminSetup; app?: string; error: (field: keyof AdminSetup) => string | undefined } = $props();
</script>

<TextField label={t('title')} help={t('titleHelp', { app })} bind:value={setup.title} name="setup-title" maxlength={100} autocomplete="off" required error={error('title')} />
<TextField label={t('user')} help={t('userHelp', { app })} bind:value={setup.admin_user} name="setup-user" maxlength={60} autocomplete="off" autocapitalize="off" spellcheck={false} required error={error('admin_user')} />
<TextField label={t('email')} help={t('emailHelp', { app })} type="email" bind:value={setup.admin_email} name="setup-email" maxlength={100} autocomplete="off" autocapitalize="off" spellcheck={false} required error={error('admin_email')} />
<div class="grid gap-2">
  <PasswordField label={t('password')} help={t('passwordHelp')} name="setup-password" autocomplete="new-password" bind:value={setup.admin_password} error={error('admin_password')} />
  <div class="flex flex-wrap gap-2">
    <button type="button" class="btn btn-sm" onclick={() => (setup.admin_password = generatePassword())}><Icon name="key" />{t('generate')}</button>
    {#if setup.admin_password}<CopyButton value={setup.admin_password} label={t('copy')} text />{/if}
  </div>
</div>
