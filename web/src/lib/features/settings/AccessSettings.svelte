<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { changes, Draft } from '#lib/draft.svelte.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextArea from '#lib/ui/TextArea.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { covers, isAddress, panelUrl, splitNetworks, warningsFor } from './access.ts';
  import AddressJob from './AddressJob.svelte';
  import ConfirmActions from './ConfirmActions.svelte';
  import { saveSettings, type Settings } from './queries.ts';
  import SecretAddress from './SecretAddress.svelte';
  import TunnelHelp from './TunnelHelp.svelte';

  const t = messages('settings.access', {
    title: 'Address of the panel', without: 'While the field is empty, the panel is only reachable through an SSH tunnel, which is the safest choice.',
    host: 'Host name or IP address', hostHelp: 'For example panel.example.com, or the public IP address of this server. A name has to point to this server. The certificate is requested by itself.',
    byAddress: 'A name is the better choice. The certificate for an IP address is valid for only about 6 days. The panel renews it by itself, and port 80 has to stay reachable from the internet for that. Passkeys don’t work with an address.',
    ips: 'Who may open it', ipsHelp: 'One address or network per line, such as 203.0.113.7 or 198.51.100.0/24. Everyone else is refused.',
    own: 'You are connected from {ip}.', addOwn: 'Add my address', noIps: 'Enter at least one address that may open the panel.', save: 'Save access', saved: 'Access saved', nothing: 'Nothing has changed', onlyOwner: 'Only an owner can change the settings.', back: 'If you lock yourself out',
    confirm: 'Change who can open the panel?', cancel: 'Cancel', apply: 'Change access', opensAt: 'The panel opens at {url} for one address or network.|The panel opens at {url} for {count} addresses or networks.',
    tunnelOnly: 'The panel can no longer be opened by name. The only way in is an SSH tunnel.', everyone: 'Everyone on the internet can open the sign-in page. This is not recommended.',
    address: 'The old name stops working. Passkeys don’t work with an IP address: whoever signs in with one needs an authenticator app first.',
    signsOut: 'Everyone is signed out, you too, and signs in again at the new address. Tools with an access token need the new address.',
    newName: 'The old name stops working. Passkeys belong to a name, so they don’t work with the new one: keep an authenticator app ready.', removed: 'Addresses you removed are refused at once. If yours changes, you are locked out too.',
  });
  let { settings }: { settings: Settings } = $props();
  const inputOf = ({ hostname, panel_ips }: Settings) => ({ hostname, networks: panel_ips.join('\n') });
  // svelte-ignore state_referenced_locally
  const draft = new Draft(inputOf(settings));
  const input = $derived(draft.value);
  $effect.pre(() => draft.follow(inputOf(settings)));
  let asking = $state(false);
  let setup = $state.raw<{ job: number; hostname: string }>();
  const disabled = !allowed('updateSettings');
  const accessOf = ({ hostname, networks }: ReturnType<typeof inputOf>) => ({ hostname: hostname.trim().toLowerCase(), panel_ips: splitNetworks(networks) });
  const next = $derived(accessOf(input));
  const sessions = createQuery(() => ({ queryKey: keys.account.sessions, queryFn: () => ok(api.GET('/account/sessions')), enabled: !disabled }));
  const ownAddress = $derived(sessions.data?.find((session) => session.current)?.ip);
  const missing = $derived(ownAddress && !/^(127\.|::1$)/.test(ownAddress) && !next.panel_ips.some((network) => covers(network, ownAddress)) ? ownAddress : undefined);

  const form = new Form(async () => {
    if (!form.check({ panel_ips: next.hostname !== '' && next.panel_ips.length === 0 && t('noIps') })) return;
    if (!Object.keys(changes(accessOf(draft.base), next)).length) return toast(t('nothing'));
    asking = true;
  }, ['hostname', 'panel_ips']);
  const apply = new Form(async () => {
    try {
      const sent = $state.snapshot(input);
      const { hostname } = accessOf(sent);
      const job = await saveSettings(changes(accessOf(draft.base), accessOf(sent)), () => draft.saved(sent));
      setup = job === undefined ? undefined : { job, hostname };
    } catch (error) {
      // The dialog goes, so that a message appears at its field.
      asking = false;
      return form.fail(error);
    }
    asking = false;
    toast(t('saved'), { type: 'success' });
  });
</script>

<div class="grid max-w-3xl gap-4">
  {#if disabled}<Notice>{t('onlyOwner')}</Notice>{/if}
  {#if setup}{#key setup}<AddressJob {...setup} />{/key}{/if}
  <Section title={t('title')} text={t('without')}>
    <form class="grid gap-4 p-4" novalidate onsubmit={form.submit}>
      {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
      <TextField label={t('host')} bind:value={input.hostname} help={t('hostHelp')} maxlength={253} autocomplete="off" autocapitalize="off" spellcheck={false} class="max-w-sm" {disabled} error={form.field('hostname')} />
      {#if isAddress(next.hostname)}<Notice>{t('byAddress')}</Notice>{/if}
      <div>
        <TextArea label={t('ips')} bind:value={input.networks} help={t('ipsHelp')} mono rows={4} spellcheck={false} {disabled} error={form.field('panel_ips')} />
        {#if missing && !disabled}
          <p class="mt-2 flex flex-wrap items-center gap-2 text-[13px]">{t('own', { ip: missing })}<button type="button" class="btn btn-sm" onclick={() => (input.networks = [...next.panel_ips, missing].join('\n'))}>{t('addOwn')}</button></p>
        {/if}
      </div>
      {#if !disabled}<div><SubmitButton label={t('save')} busy={form.busy} /></div>{/if}
    </form>
  </Section>
  {#if allowed('getEntrance')}<SecretAddress />{/if}
  <ConfirmActions {settings} />
  <Section title={t('back')}><div class="p-4"><TunnelHelp /></div></Section>
</div>

{#if asking}
  <Dialog title={t('confirm')} onclose={() => (asking = false)} onsubmit={apply.submit} busy={apply.busy}>
    <div class="grid gap-3">
      {#if next.hostname}<p class="text-[13px]">{t('opensAt', { url: panelUrl(next.hostname), count: next.panel_ips.length })}</p>{/if}
      {#if next.hostname !== settings.hostname}<Notice>{t('signsOut')}</Notice>{/if}
      {#each warningsFor(settings, next) as warning (warning)}<Notice type="warning">{t(warning)}</Notice>{/each}
      <section class="border-t border-border pt-3"><h3 class="mb-1 text-[13px] font-semibold">{t('back')}</h3><TunnelHelp /></section>
    </div>
    {#snippet footer()}
      <button type="button" class="btn" onclick={() => (asking = false)}>{t('cancel')}</button>
      <SubmitButton label={t('apply')} busy={apply.busy} danger />
    {/snippet}
  </Dialog>
{/if}
