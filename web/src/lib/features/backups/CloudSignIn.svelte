<script lang="ts">
  import { tick } from 'svelte';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import CopyButton from '#lib/ui/CopyButton.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import PasswordField from '#lib/ui/PasswordField.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { MICROSOFT_REDIRECT, type CloudKind } from './backup.ts';

  const t = messages('backups.cloud', {
    title: 'Connect {service}', step: 'Step {n} of 2', app: 'Register an app of your own', why: 'The panel signs in with an app that belongs to you, so nobody else stands between your server and your storage. You do this once.', signIn: 'Sign in and copy the address', newTab: '(opens in a new tab)',
    gApi: 'Create a project in the Google Cloud console and switch on the Google Drive API.', gApiLink: 'Google Drive API', gPublish: 'Fill in the name of the app, choose “External” and publish the app. While it is in testing, Google ends the access after a week.', gPublishLink: 'Audience of the app', gClient: 'Create a client of the type “Desktop app” and copy its ID and secret.', gClientLink: 'Clients', gRights: 'The panel can only see the files that it created there.',
    mApp: 'Register an app at Microsoft. Allow accounts of any organization and personal accounts.', mAppLink: 'App registrations', mRedirect: 'Choose the platform “Web” and enter this redirect address:', mSecret: 'Create a client secret under “Certificates & secrets” and copy its value, not its ID. When it expires, connect again with a new one.', mRights: 'Microsoft gives the app access to all files of the account. Use an account that is only for backups.',
    clientId: 'Client ID', clientSecret: 'Client secret', tenant: 'Directory ID (tenant)', tenantHelp: 'Only if the app is limited to one organization.', keep: 'Leave empty to keep the stored one.', noId: 'Enter the client ID of your app.', noSecret: 'Enter the client secret of your app.',
    open: 'Open the sign-in', openText: 'Sign in there and allow the access.', broken: 'Your browser then ends on a page that doesn’t load. That is right: the address points to your own computer, where nothing answers, and it holds the confirmation for the panel.', paste: 'Copy the whole address from the address bar and paste it here.', address: 'Address of the page that doesn’t load', noAddress: 'Paste the address first.', limit: 'You have 15 minutes. After that, go back and start again.',
    redirect: 'If Microsoft complains about the redirect address, enter exactly this one in your app:', next: 'Next', back: 'Back', cancel: 'Cancel', connect: 'Connect', copy: 'Copy',
  });
  export type NewCloudTarget = { kind: CloudKind; name: string; folder: string; password?: string };
  /** Gives a new target or, with `again`, renews the access of one that is there. The password comes only with a new one. */
  let { kind, fresh, again, onclose, onconnected }: { kind: CloudKind; fresh?: NewCloudTarget; again?: number; onclose: () => void; onconnected: (password?: string) => void } = $props();
  const service = $derived(kind === 'gdrive' ? 'Google Drive' : 'OneDrive');
  let clientId = $state('');
  let clientSecret = $state('');
  let tenant = $state('');
  let address = $state('');
  let waiting = $state.raw<Schemas['CloudSignIn']>();
  let heading = $state<HTMLElement>();

  async function show(next: Schemas['CloudSignIn'] | undefined) {
    waiting = next;
    address = '';
    await tick();
    heading?.focus();
  }
  const app = new Form(async () => {
    const id = clientId.trim();
    const secret = clientSecret.trim();
    if (!app.check({ client_id: !again && !id && t('noId'), client_secret: !again && !secret && t('noSecret') })) return;
    const own = { ...(id && { client_id: id }), ...(secret && { client_secret: secret }), ...(tenant.trim() && { tenant: tenant.trim() }) };
    await show(await ok(api.POST('/backup-targets/sign-in', { body: again ? { target_id: again, ...own } : { ...fresh, ...own } })));
  }, ['client_id', 'client_secret', 'tenant']);
  const answer = new Form(async () => {
    if (!answer.check({ address: !address.trim() && t('noAddress') })) return;
    const { password } = await ok(api.POST('/backup-targets/sign-in/finish', { body: { address: address.trim() } }));
    void queryClient.invalidateQueries({ queryKey: keys.backupTargets });
    onconnected(password);
  }, ['address']);
  const form = $derived(waiting ? answer : app);
</script>

{#snippet out(href: string, label: string)}
  <a class="link inline-flex items-center gap-1" {href} target="_blank" rel="noopener noreferrer">{label}<Icon name="external-link" class="size-3.5" /><span class="sr-only">{t('newTab')}</span></a>
{/snippet}
{#snippet redirect(value: string)}
  <span class="mt-1 flex flex-wrap items-center gap-2"><code class="font-mono text-xs break-all select-all">{value}</code><CopyButton {value} label={t('copy')} text /></span>
{/snippet}

<Dialog title={t('title', { service })} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    <div>
      <p class="text-xs text-muted">{t('step', { n: waiting ? 2 : 1 })}</p>
      <h3 class="text-[15px] font-semibold outline-none" tabindex="-1" data-autofocus bind:this={heading}>{waiting ? t('signIn') : t('app')}</h3>
    </div>
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    {#if waiting}
      <ol class="grid list-decimal gap-3 ps-5 text-[13px]">
        <li>{t('openText')}<span class="mt-1.5 block"><a class="btn btn-sm" href={waiting.url} target="_blank" rel="noopener noreferrer">{t('open')}<Icon name="external-link" /><span class="sr-only">{t('newTab')}</span></a></span></li>
        <li>{t('broken')}</li>
        <li>{t('paste')}</li>
      </ol>
      <TextField label={t('address')} bind:value={address} help={t('limit')} mono autocomplete="off" autocapitalize="off" spellcheck={false} maxlength={8192} placeholder="{waiting.redirect_uri}?state=…" required error={answer.field('address')} />
      {#if kind === 'onedrive'}<p class="text-xs text-muted">{t('redirect')}{@render redirect(waiting.redirect_uri)}</p>{/if}
    {:else}
      <p class="text-[13px] text-muted">{t('why')}</p>
      <ol class="grid list-decimal gap-2.5 ps-5 text-[13px]">
        {#if kind === 'gdrive'}
          <li>{t('gApi')} {@render out('https://console.cloud.google.com/apis/library/drive.googleapis.com', t('gApiLink'))}</li>
          <li>{t('gPublish')} {@render out('https://console.cloud.google.com/auth/audience', t('gPublishLink'))}</li>
          <li>{t('gClient')} {@render out('https://console.cloud.google.com/auth/clients', t('gClientLink'))}</li>
        {:else}
          <li>{t('mApp')} {@render out('https://portal.azure.com/#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade', t('mAppLink'))}</li>
          <li>{t('mRedirect')}{@render redirect(MICROSOFT_REDIRECT)}</li>
          <li>{t('mSecret')}</li>
        {/if}
      </ol>
      <Notice type={kind === 'gdrive' ? 'info' : 'warning'}>{t(kind === 'gdrive' ? 'gRights' : 'mRights')}</Notice>
      <TextField label={t('clientId')} bind:value={clientId} help={again ? t('keep') : undefined} mono autocomplete="off" autocapitalize="off" spellcheck={false} maxlength={512} required={!again} error={app.field('client_id')} />
      <PasswordField label={t('clientSecret')} name="client-secret" autocomplete="off" bind:value={clientSecret} help={again ? t('keep') : undefined} required={!again} error={app.field('client_secret')} />
      {#if kind === 'onedrive'}<TextField label={t('tenant')} bind:value={tenant} help={again ? `${t('tenantHelp')} ${t('keep')}` : t('tenantHelp')} mono autocomplete="off" autocapitalize="off" spellcheck={false} maxlength={64} error={app.field('tenant')} />{/if}
    {/if}
  </div>
  {#snippet footer()}
    {#if waiting}<button type="button" class="btn" onclick={() => show(undefined)}>{t('back')}</button>{:else}<button type="button" class="btn" onclick={onclose}>{fresh ? t('back') : t('cancel')}</button>{/if}
    <SubmitButton label={waiting ? t('connect') : t('next')} busy={form.busy} />
  {/snippet}
</Dialog>
