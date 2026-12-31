<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { onDestroy } from 'svelte';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { jobOver, watchJobs } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { session } from '#lib/session.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import DeviceCode from './DeviceCode.svelte';
  import { vpnOptions, type Vpn } from './vpn.ts';

  const t = messages('vpn.add', {
    title: 'Add a device', step: 'Step {n} of 2', name: 'Name', nameHelp: 'So that you find it in the list, such as “My phone”.', noName: 'Enter a name.', kind: 'What goes through the VPN?',
    everything: 'All traffic', everythingText: 'Everything the device does on the internet goes through this server. Good in strange networks.', everythingOff: 'Not possible while “Internet through the server” is off. You can switch it on in the list below the devices.',
    server: 'Only this server', serverText: 'The device reaches this server, and everything else stays as it is. Only for the official WireGuard apps, not for wg-quick or a router.',
    next: 'Next', cancel: 'Cancel', codeTitle: 'Set up “{name}”', connecting: 'Waiting for the first connection…', later: 'Not connected yet. The list of devices shows it as soon as it is.',
    connected: '“{name}” is connected', connectedPanel: 'You can open the panel there now, at its usual address. If you ever lose the device, delete it in the list.', connectedText: 'If you ever lose the device, delete it in the list.',
    installed: 'It’s on my device', done: 'Done', close: 'Close', failed: 'The server could not add the device, so its code doesn’t work. Delete the device in the list, and add it again.',
    lostTitle: 'Close without setting up the device?', lostBody: 'The code and the file are shown only this once. Without them you have to delete the device and add it again.', lost: 'Close anyway',
  });
  const LOOK_MS = 3000;
  const LOOK_FOR_MS = 5 * 60_000;
  let { vpn, onclose }: { vpn: Vpn; onclose: () => void } = $props();
  let name = $state('');
  // svelte-ignore state_referenced_locally
  let everything = $state(vpn.internet);
  let id = $state<number>();
  /** Holds the private key: only here, and gone as soon as nobody needs it any more. */
  let secret = $state.raw<Pick<Schemas['VpnDeviceAdded'], 'config' | 'qr_svg'>>();
  let taken = $state(false);
  let failed = $state<string>();
  let looking = $state(false);
  let end = $state<HTMLButtonElement>();

  const query = createQuery(() => ({ ...vpnOptions(), refetchInterval: looking ? LOOK_MS : false })); // pauses by itself while the tab is hidden
  const connected = $derived(id !== undefined && Boolean(query.data?.devices.find((device) => device.id === id)?.handshake_at));

  const form = new Form(async () => {
    if (!form.check({ name: !name.trim() && t('noName') })) return;
    const { job_id, id: added, ...rest } = await ok(api.POST('/vpn/devices', { body: { name: name.trim(), everything } }), { foreign: true });
    secret = rest;
    id = added;
    looking = true;
    void follow(job_id);
  }, ['name', 'everything']);

  /** The code is on screen at once. It works when the job is done. */
  async function follow(job_id: number) {
    watchJobs([{ job_id }]);
    await jobOver(job_id);
    const job = await ok(api.GET('/jobs/{id}', { params: { path: { id: job_id } } })).then(({ job }) => job, () => undefined);
    if (job && job.state !== 'done') {
      failed = job.error;
      forget();
    }
    await queryClient.invalidateQueries({ queryKey: keys.vpn });
  }
  function forget() {
    secret = undefined;
    looking = false;
  }
  onDestroy(forget);
  $effect(() => (secret ? session.stay() : undefined)); // the session may end meanwhile
  $effect(() => {
    if (!looking) return;
    const timer = setTimeout(() => (looking = false), LOOK_FOR_MS);
    return () => clearTimeout(timer);
  });
  $effect(() => {
    if (!connected) return;
    forget();
    if (!document.activeElement?.closest('[data-footer]')) end?.focus(); // what had the focus is gone
  });
</script>

{#if id === undefined}
  <Dialog title={t('title')} {onclose} onsubmit={form.submit} busy={form.busy}>
    <div class="grid gap-4">
      <p class="text-xs text-muted">{t('step', { n: 1 })}</p>
      {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
      <TextField label={t('name')} help={t('nameHelp')} bind:value={name} maxlength={60} autocomplete="off" required error={form.field('name')} />
      <fieldset class="grid gap-2">
        <legend class="label">{t('kind')}</legend>
        {#each [true, false] as all (all)}
          {const kind = all ? 'everything' : 'server'}
          <label class="choice"><input type="radio" class="checkbox mt-0.5" name="kind" value={all} bind:group={everything} disabled={all && !vpn.internet} aria-describedby="kind-{kind}" /><span class="min-w-0"><span class="block text-[13px] font-medium">{t(kind)}</span><span id="kind-{kind}" class="help mt-0 block">{t(all && !vpn.internet ? 'everythingOff' : `${kind}Text`)}</span></span></label>
        {/each}
        {#if form.field('everything')}<p class="text-xs text-danger" role="alert">{form.field('everything')}</p>{/if}
      </fieldset>
    </div>
    {#snippet footer()}
      <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
      <SubmitButton label={t('next')} busy={form.busy} />
    {/snippet}
  </Dialog>
{:else}
  <Dialog title={t('codeTitle', { name: name.trim() })} size="lg" {onclose} untaken={{ title: t('lostTitle'), body: t('lostBody'), action: t('lost') }}>
    <div class="grid gap-4" data-untaken={secret && !taken ? '' : undefined}>
      {#if secret}
        <p class="text-xs text-muted" tabindex="-1" data-autofocus>{t('step', { n: 2 })}</p>
        <DeviceCode {secret} endpoint={vpn.endpoint} ontaken={() => (taken = true)} />
      {/if}
      <!-- Stays in the page, so that the good news is read out. -->
      <div role="status" class={failed === undefined ? '' : 'hidden'}>
        {#if connected}
          <div class="flex flex-col items-center gap-1 px-4 py-8 text-center">
            <span class="chip chip-success size-11"><Icon name="check" /></span>
            <h3 class="mt-2 text-[15px] font-semibold">{t('connected', { name: name.trim() })}</h3>
            <p class="max-w-md text-[13px] text-muted">{t(vpn.panel && !vpn.warnings.includes('address_unknown') ? 'connectedPanel' : 'connectedText')}</p>
          </div>
        {:else if failed === undefined}
          <p class="flex items-center gap-2 text-[13px] text-muted"><Icon name="circle-dashed" />{t(looking ? 'connecting' : 'later')}</p>
        {/if}
      </div>
      {#if failed !== undefined}<Notice type="error"><p>{t('failed')}</p><p class="mt-1">{failed}</p></Notice>{/if}
    </div>
    {#snippet footer()}
      <button type="button" class="btn btn-primary" bind:this={end} onclick={onclose}>{t(connected ? 'done' : failed !== undefined ? 'close' : 'installed')}</button>
    {/snippet}
  </Dialog>
{/if}
