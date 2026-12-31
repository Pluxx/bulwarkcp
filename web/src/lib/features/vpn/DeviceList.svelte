<script lang="ts">
  import { SvelteSet } from 'svelte/reactivity';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import { fold } from '#lib/ui/motion.ts';
  import State from '#lib/ui/State.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { tip } from '#lib/ui/tip.ts';
  import { isConnected, vpnJob, type Vpn, type VpnDevice } from './vpn.ts';

  const t = messages('vpn.devices', {
    label: 'Devices of the VPN', everything: 'All traffic', server: 'Only this server', connected: 'Connected', last: 'Last connected:', never: 'Never connected', traffic: '{amount} transferred', since: 'Since the last start of the VPN',
    neverText: 'Switch the tunnel on in the WireGuard app of the device. If it stays like this, the firewall of your provider may block UDP port {port}. If the code is lost, delete the device and add it again.',
    here: 'You are here through this device. To delete it, open the panel another way.', remove: 'Delete {name}', removing: 'Deleting…',
    title: 'Delete the device “{name}”?', body: 'It can no longer connect to this server from now on. Nothing is deleted on the device itself. To let it in again, you add it as a new one.',
    bodyAll: 'It can no longer connect to this server from now on, and has no internet until the tunnel is switched off in its WireGuard app. To let it in again, you add it as a new one.', action: 'Delete device',
  });
  /** `now`: when the server answered. `ondelete` runs when the button that was used is about to go. */
  let { vpn, now, ondelete }: { vpn: Vpn; now: number; ondelete: () => void } = $props();
  const removing = new SvelteSet<number>();

  async function remove({ id, name, everything }: VpnDevice) {
    if (!(await confirmAction({ title: t('title', { name }), body: t(everything ? 'bodyAll' : 'body'), action: t('action'), danger: true }))) return;
    await attempt(() => vpnJob(ok(api.DELETE('/vpn/devices/{id}', { params: { path: { id } } })), () => {
      removing.add(id);
      ondelete();
    }));
    removing.delete(id);
  }
</script>

<ul class="divide-y divide-border border-t border-border" aria-label={t('label')}>
  {#each vpn.devices as device (device.id)}
    {const { id, name, handshake_at: seen } = $derived(device)}
    <li class="flex items-start gap-x-3 px-4 py-3" out:fold>
      <div class="grid min-w-0 flex-1 gap-0.5">
        <div class="flex flex-wrap items-center gap-x-3 gap-y-0.5">
          <p class="min-w-0 text-[13px] font-medium [overflow-wrap:anywhere]">{name}</p>
          {#if isConnected(device, now)}<State state="ok" label={t('connected')} />{/if}
        </div>
        <p class="flex flex-wrap gap-x-3 text-xs text-muted">
          <span>{t(device.everything ? 'everything' : 'server')}</span>
          {#if !seen}<span>{t('never')}</span>{:else if !isConnected(device, now)}<span>{t('last')} <Time at={seen} /></span>{/if}
          {#if device.received + device.sent}<span {...tip(t('since'))}>{t('traffic', { amount: bytes(device.received + device.sent) })}</span>{/if}
        </p>
        {#if id === vpn.current}<p class="text-xs font-medium">{t('here')}</p>{/if}
        {#if !seen && !removing.has(id)}<p class="max-w-prose text-xs text-muted">{t('neverText', { port: String(vpn.port) })}</p>{/if}
      </div>
      {#if removing.has(id)}
        <span class="flex min-h-6 items-center gap-1.5 text-[13px] text-muted" role="status"><Icon name="loader" class="spin" />{t('removing')}</span>
      {:else if allowed('deleteVpnDevice') && id !== vpn.current}
        <button type="button" class="btn btn-sm btn-ghost btn-icon" aria-label={t('remove', { name })} onclick={() => void remove(device)}><Icon name="trash" /></button>
      {/if}
    </li>
  {/each}
</ul>
