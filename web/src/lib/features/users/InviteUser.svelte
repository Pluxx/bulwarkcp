<script lang="ts">
  import { maskEmails } from '#lib/mask.ts';
  import { api, ok } from '#lib/api/client.ts';
  import type { Role, Schemas } from '#lib/api/types.ts';
  import { viaTunnel } from '#lib/features/system/queries.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { dateTime } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SecretOnce from '#lib/ui/SecretOnce.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import AccessFields from './AccessFields.svelte';
  import { LIMIT_FIELDS, limitProblems, toLimitDraft, toLimits } from './limits.ts';
  import { choosesSites, needsSites } from './roles.ts';

  const t = messages('users.invite', {
    title: 'Invite a person', email: 'Email', emailHelp: 'The invitation works only for this address. The panel sends no email: you pass on the link yourself.', noEmail: 'Enter an email address.', noSites: 'Choose at least one site, or the person sees nothing.',
    cancel: 'Cancel', submit: 'Create link', ready: 'Invitation for {email}', link: 'Invitation link', note: 'It works once, until {time}, and is not shown again. Send it over a channel you trust.', done: 'Done',
    tunnel: 'You opened the panel through an SSH tunnel, so this link starts with {origin} and needs a tunnel too. To invite people without one, first set a host name under Settings, Access.',
  });
  let { onclose }: { onclose: () => void } = $props();
  let email = $state('');
  let role = $state<Role>('developer');
  let sites = $state<number[]>([]);
  let limits = $state(toLimitDraft());
  let invite = $state.raw<Schemas['Invite']>();

  const form = new Form(async () => {
    const address = email.trim();
    if (!form.check({ email: !/^\S+@\S+$/.test(address) && t('noEmail'), site_ids: needsSites(role) && !sites.length && t('noSites'), ...(role === 'customer' && limitProblems(limits)) })) return;
    invite = await ok(api.POST('/users/invite', { body: { email: address, role, site_ids: choosesSites(role) ? $state.snapshot(sites) : [], ...(role === 'customer' && { customer: toLimits(limits) }) } }));
    void queryClient.invalidateQueries({ queryKey: keys.invites });
  }, ['email', 'site_ids', ...LIMIT_FIELDS]);
</script>

{#if invite}
  <Dialog title={t('ready', { email: maskEmails(email.trim()) })} {onclose}>
    <div class="grid gap-3">
      <SecretOnce label={t('link')} value={invite.url} note={t('note', { time: dateTime(invite.expires_at) })} />
      {#if viaTunnel()}<Notice>{t('tunnel', { origin: location.origin })}</Notice>{/if}
    </div>
    {#snippet footer()}<button type="button" class="btn" onclick={onclose}>{t('done')}</button>{/snippet}
  </Dialog>
{:else}
  <Dialog title={t('title')} {onclose} onsubmit={form.submit} busy={form.busy}>
    <div class="grid gap-4">
      {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
      <TextField label={t('email')} type="email" bind:value={email} help={t('emailHelp')} maxlength={200} autocomplete="off" required error={form.field('email')} />
      <AccessFields bind:role bind:sites bind:limits error={(name) => form.field(name)} />
    </div>
    {#snippet footer()}
      <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
      <SubmitButton label={t('submit')} busy={form.busy} />
    {/snippet}
  </Dialog>
{/if}
