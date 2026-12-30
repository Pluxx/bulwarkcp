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
  import { guardLeave } from '#lib/features/sites/leave.ts';
  import { MICROSOFT_REDIRECT, type CloudKind } from './backup.ts';
  import { addressMistake, AppDetails, idMistake, secretMistake, wholeAddress } from './cloud.svelte.ts';

  const t = messages('backups.cloud', {
    title: 'Connect {service}', step: 'Step {n} of {total}', app: 'Register an app of your own', why: 'The panel signs in with an app that belongs to you, so nobody else stands between your server and your storage. You do this once.', signIn: 'Sign in and copy the address', newTab: '(opens in a new tab)',
    gApi: 'Create a project in the Google Cloud console and switch on the Google Drive API.', gApiLink: 'Google Drive API', gPublish: 'Fill in the name of the app, choose “External” and publish the app. While it is in testing, Google ends the access after a week.', gPublishLink: 'Audience of the app', gClient: 'Create a client of the type “Desktop app” and copy its ID and secret.', gClientLink: 'Clients', gRights: 'The panel can only see the files that it created there.',
    mApp: 'Register an app at Microsoft. Allow accounts of any organization and personal accounts.', mAppLink: 'App registrations', mRedirect: 'Choose the platform “Web” and enter this redirect address:', mSecret: 'Create a client secret under “Certificates & secrets” and copy its value, not its ID. When it expires, connect again with a new one.', mRights: 'Microsoft gives the app access to all files of the account. Use an account that is only for backups.',
    dApi: 'Create a project of its own, not the one for backups, and switch on the Google Drive API for it.', dPersonal: 'Open the page for personal use and create a client of the type “Desktop app”.', dPersonalLink: 'Personal use', dCopy: 'Copy the client ID and the secret into the fields below. Google shows the secret only once.', dFallback: 'If Google doesn’t offer personal use', dAzure: 'An app at Microsoft needs an Azure account with a subscription. The account of the drive itself needs none.', dRights: 'The access is read-only, but it covers all files of the account. It is stored encrypted on this server; whoever takes over the server could read the drive.',
    clientId: 'Client ID', clientSecret: 'Client secret', tenant: 'Directory ID (tenant)', tenantHelp: 'Only if the app is limited to one organization.', keep: 'Leave empty to keep the stored one.', noId: 'Enter the client ID of your app.', noSecret: 'Enter the client secret of your app.',
    idIsSecret: 'This is the client secret. It belongs in the field below.', idGoogle: 'The client ID ends in .apps.googleusercontent.com.', idMicrosoft: 'The client ID has the form 00000000-0000-0000-0000-000000000000.', secretIsId: 'This is the client ID. It belongs in the field above.', secretNoValue: 'This is the ID of the secret. Copy its value instead.',
    addressWrong: 'Copy the whole address from the address bar of the browser. It starts with {start}.', addressEmpty: 'This address holds no answer to the sign-in. Copy it after you allowed the access.', addressOld: 'This address belongs to an earlier sign-in. Open the sign-in again and copy the new address.', leave: 'What you entered to connect {service} would be lost.',
    open: 'Open the sign-in', openText: 'Sign in there and allow the access.', broken: 'Your browser then ends on a page that doesn’t load. That is right: the address points to your own computer, where nothing answers, and it holds the confirmation for the panel.', paste: 'Copy the whole address from the address bar and paste it here.', address: 'Address of the page that doesn’t load', noAddress: 'Paste the address first.', limit: 'You have 15 minutes. After that, go back and start again.',
    redirect: 'If Microsoft complains about the redirect address, enter exactly this one in your app:', next: 'Next', back: 'Back', cancel: 'Cancel', connect: 'Connect', copy: 'Copy',
  });
  /** Who asks for the access, if it isn't a backup target. */
  export type Access = { start: (own: { client_id?: string; client_secret?: string; tenant?: string }) => Promise<Schemas['CloudSignIn']>; finish: (address: string) => Promise<void> };
  export type NewCloudTarget = { kind: CloudKind; name: string; folder: string; password?: string };
  /** Gives a new target or, with `again`, renews the access of one that is there. The password comes only with a new one. */
  let { kind, fresh, again, access, typed = new AppDetails(), onback, onclose, onconnected }: { kind: CloudKind; fresh?: NewCloudTarget; again?: number; access?: Access; typed?: AppDetails; /** To the step before, if there is one. */ onback?: () => void; onclose: () => void; onconnected: (password?: string) => void } = $props();
  const service = $derived(kind === 'gdrive' ? 'Google Drive' : 'OneDrive');
  let address = $state('');
  let waiting = $state.raw<Schemas['CloudSignIn']>();
  let heading = $state<HTMLElement>();

  async function show(next: Schemas['CloudSignIn'] | undefined) {
    waiting = next;
    address = '';
    left = {};
    await tick();
    heading?.focus();
  }

  /** Fields that somebody pasted into or left: from then on a mistake shows at once, but not while typing. */
  let left = $state.raw<Partial<Record<keyof typeof mistakes, true>>>({});
  const mistakes = $derived.by(() => {
    const at = waiting && addressMistake(address, waiting.url);
    const id = idMistake(kind, typed.client_id);
    const secret = secretMistake(kind, typed.client_secret);
    return { client_id: id && t(id), client_secret: secret && t(secret), address: at && t(at, { start: waiting!.redirect_uri }) };
  });
  type Name = 'client_id' | 'client_secret' | 'tenant' | 'address';
  function tidy(...names: Name[]) {
    for (const name of names) name === 'address' ? (address = wholeAddress(address)) : (typed[name] = typed[name].trim());
  }
  function check({ target }: Event) {
    const name = (target as HTMLInputElement).name as Name;
    if (!(name in typed) && name !== 'address') return;
    // A paste is in the field only afterwards.
    setTimeout(() => {
      tidy(name);
      left = { ...left, [name]: true };
    });
  }
  const problem = (form: Form, name: keyof typeof mistakes) => (left[name] && mistakes[name]) || form.field(name);
  guardLeave(() => (typed.client_id || typed.client_secret || waiting ? t('leave', { service }) : undefined));

  const app = new Form(async () => {
    tidy('client_id', 'client_secret', 'tenant');
    const { client_id: id, client_secret: secret, tenant } = typed;
    if (!app.check({ client_id: !again && !id ? t('noId') : mistakes.client_id, client_secret: !again && !secret ? t('noSecret') : mistakes.client_secret })) return;
    const own = { ...(id && { client_id: id }), ...(secret && { client_secret: secret }), ...(tenant && { tenant }) };
    await show(await (access ? access.start(own) : ok(api.POST('/backup-targets/sign-in', { body: again ? { target_id: again, ...own } : { ...fresh, ...own } }))));
  }, ['client_id', 'client_secret', 'tenant']);
  const answer = new Form(async () => {
    tidy('address');
    if (!answer.check({ address: address ? mistakes.address : t('noAddress') })) return;
    if (access) {
      await access.finish(address);
      return onconnected();
    }
    const { password } = await ok(api.POST('/backup-targets/sign-in/finish', { body: { address } }));
    void queryClient.invalidateQueries({ queryKey: keys.backupTargets });
    onconnected(password);
  }, ['address']);
  const form = $derived(waiting ? answer : app);
</script>

{#snippet out(href: string, label: string)}
  <span class="mt-1.5 block"><a class="btn btn-sm" {href} target="_blank" rel="noopener noreferrer">{label}<Icon name="external-link" /><span class="sr-only">{t('newTab')}</span></a></span>
{/snippet}
{#snippet own()}
  <li>{t('gPublish')} {@render out('https://console.cloud.google.com/auth/audience', t('gPublishLink'))}</li>
  <li>{t('gClient')} {@render out('https://console.cloud.google.com/auth/clients', t('gClientLink'))}</li>
{/snippet}
{#snippet redirect(value: string)}
  <span class="mt-1 flex flex-wrap items-center gap-2"><code class="font-mono text-xs break-all select-all">{value}</code><CopyButton {value} label={t('copy')} text /></span>
{/snippet}

<Dialog title={t('title', { service })} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4" onfocusout={check} onpaste={check}>
    <div>
      <p class="text-xs text-muted">{t('step', { n: (waiting ? 2 : 1) + Number(!!onback), total: onback ? 3 : 2 })}</p>
      <h3 class="text-[15px] font-semibold outline-none" tabindex="-1" data-autofocus bind:this={heading}>{waiting ? t('signIn') : t('app')}</h3>
    </div>
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    {#if waiting}
      <ol class="grid list-decimal gap-3 ps-5 text-[13px]">
        <li>{t('openText')}<span class="mt-1.5 block"><a class="btn btn-sm" href={waiting.url} target="_blank" rel="noopener noreferrer">{t('open')}<Icon name="external-link" /><span class="sr-only">{t('newTab')}</span></a></span></li>
        <li>{t('broken')}</li>
        <li>{t('paste')}</li>
      </ol>
      <TextField label={t('address')} name="address" bind:value={address} help={t('limit')} mono autocomplete="off" autocapitalize="off" spellcheck={false} maxlength={8192} placeholder="{waiting.redirect_uri}?state=…" required error={problem(answer, 'address')} />
      {#if kind === 'onedrive'}<p class="text-xs text-muted">{t('redirect')}{@render redirect(waiting.redirect_uri)}</p>{/if}
    {:else}
      <p class="text-[13px] text-muted">{t('why')}</p>
      {#if kind === 'onedrive' && access}<Notice type="warning">{t('dAzure')}</Notice>{/if}
      <ol class="grid list-decimal gap-2.5 ps-5 text-[13px]">
        {#if kind === 'gdrive' && access}
          <li>{t('dApi')} {@render out('https://console.cloud.google.com/apis/library/drive.googleapis.com', t('gApiLink'))}</li>
          <li>
            {t('dPersonal')} {@render out('https://console.cloud.google.com/auth/overview/personal', t('dPersonalLink'))}
            <details class="mt-1.5"><summary class="min-h-6 cursor-pointer text-muted">{t('dFallback')}</summary><ol class="mt-1.5 grid list-[lower-alpha] gap-2.5 ps-5">{@render own()}</ol></details>
          </li>
          <li>{t('dCopy')}</li>
        {:else if kind === 'gdrive'}
          <li>{t('gApi')} {@render out('https://console.cloud.google.com/apis/library/drive.googleapis.com', t('gApiLink'))}</li>
          {@render own()}
        {:else}
          <li>{t('mApp')} {@render out('https://portal.azure.com/#view/Microsoft_AAD_RegisteredApps/ApplicationsListBlade', t('mAppLink'))}</li>
          <li>{t('mRedirect')}{@render redirect(MICROSOFT_REDIRECT)}</li>
          <li>{t('mSecret')}</li>
        {/if}
      </ol>
      <!-- The step before said it already. -->
      {#if !onback}<Notice type={kind === 'gdrive' && !access ? 'info' : 'warning'}>{t(access ? 'dRights' : kind === 'gdrive' ? 'gRights' : 'mRights')}</Notice>{/if}
      <TextField label={t('clientId')} name="client_id" bind:value={typed.client_id} help={again ? t('keep') : undefined} mono autocomplete="off" autocapitalize="off" spellcheck={false} maxlength={512} required={!again} error={problem(app, 'client_id')} />
      <PasswordField label={t('clientSecret')} name="client_secret" autocomplete="off" bind:value={typed.client_secret} help={again ? t('keep') : undefined} required={!again} error={problem(app, 'client_secret')} />
      {#if kind === 'onedrive'}<TextField label={t('tenant')} name="tenant" bind:value={typed.tenant} help={again ? `${t('tenantHelp')} ${t('keep')}` : t('tenantHelp')} mono autocomplete="off" autocapitalize="off" spellcheck={false} maxlength={64} error={app.field('tenant')} />{/if}
    {/if}
  </div>
  {#snippet footer()}
    {#if waiting}<button type="button" class="btn" onclick={() => show(undefined)}>{t('back')}</button>{:else}<button type="button" class="btn" onclick={onback ?? onclose}>{again ? t('cancel') : t('back')}</button>{/if}
    <SubmitButton label={waiting ? t('connect') : t('next')} busy={form.busy} />
  {/snippet}
</Dialog>
