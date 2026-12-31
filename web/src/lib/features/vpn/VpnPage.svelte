<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { tick } from 'svelte';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import AddDevice from './AddDevice.svelte';
  import DeviceList from './DeviceList.svelte';
  import { isConnected, MOST_DEVICES, serverIn, vpnOptions } from './vpn.ts';
  import VpnForm from './VpnForm.svelte';
  import VpnSwitches from './VpnSwitches.svelte';
  import VpnWarnings from './VpnWarnings.svelte';

  const t = messages('vpn', {
    on: 'On: one device, {connected} connected now|On: {count} devices, {connected} connected now', ready: 'On: no device yet', down: 'The VPN isn’t running',
    text: 'A protected way from your phone and computer to this server, from anywhere.', downText: 'Devices can’t connect at the moment. An owner can switch the VPN off and on again under Settings, Features. The devices stay.', mapped: 'Devices reach the panel and your websites at {addresses}, too (ports 80, 443 and 844). For SSH they use {server}.', log: 'Show log', features: 'Go to the features',
    onlyOwner: 'Only an owner can add devices and change the VPN.', devices: 'Devices', add: 'Add device', full: 'More than 50 devices aren’t possible. Delete one that nobody uses any more.',
    none: 'Add your first device', noneText: 'Your phone or computer then reaches this server through a protected connection, also from a strange network. All it takes is the free WireGuard app and a code to scan.', noneOthers: 'No devices yet', noneOthersText: 'An owner can add phones and computers here. They then reach this server through a protected connection.',
  });
  const REFRESH = 30_000;
  const query = createQuery(() => ({ ...vpnOptions(), refetchInterval: ({ state }) => (state.data?.devices.length ? REFRESH : false) }));
  const now = $derived(query.dataUpdatedAt / 1000);
  const owner = $derived(allowed('addVpnDevice'));
  let adding = $state(false);
  let busy = $state(false);
  let first = $state<HTMLButtonElement>();
  let more = $state<HTMLButtonElement>();
  let list = $state<HTMLElement>();

  /** The button that was used can be gone: from the empty page, or with its device. */
  async function keepFocus() {
    await tick();
    if (document.activeElement === document.body) (more ?? first ?? list)?.focus();
  }
  function close() {
    adding = false;
    void keepFocus();
  }
</script>

<Load {query} rows={6}>
  {#snippet children(vpn)}
    <div class="grid max-w-3xl gap-4">
      <section class="card flex items-start gap-3 px-4 py-3" aria-labelledby="vpn-state">
        <Icon name="vpn" class="mt-0.5 {vpn.up ? 'text-success' : 'text-warning'}" />
        <div class="min-w-0 flex-1">
          <h2 id="vpn-state" class="text-[15px] font-semibold">
            {vpn.up ? (vpn.devices.length ? t('on', { count: vpn.devices.length, connected: vpn.devices.filter((device) => isConnected(device, now)).length }) : t('ready')) : t('down')}
          </h2>
          <p class="max-w-prose text-[13px] text-muted">{t(vpn.up ? 'text' : 'downText')} {#if !owner}{t('onlyOwner')}{/if}</p>
          {#if vpn.up && vpn.mapped.length}<p class="mt-1 max-w-prose text-[13px] text-muted">{t('mapped', { addresses: vpn.mapped.join(', '), server: serverIn(vpn.network) })}</p>{/if}
          {#if !vpn.up}
            <p class="mt-2 flex flex-wrap gap-2">
              {#if allowed('setFeature')}<a class="btn btn-sm" href="/settings/features">{t('features')}</a>{/if}
              {#if allowed('readSystemLog')}<a class="btn btn-sm" href="/system/log?source=panel">{t('log')}</a>{/if}
            </p>
          {/if}
        </div>
      </section>
      <VpnWarnings {vpn} checking={query.isFetching} oncheck={() => void query.refetch()} />
      {#if vpn.devices.length}
        <div tabindex="-1" bind:this={list}>
          <Section title={t('devices')}>
            {#snippet actions()}
              {#if owner && vpn.devices.length < MOST_DEVICES}<button type="button" class="btn btn-sm btn-primary" bind:this={more} onclick={() => (adding = true)}><Icon name="plus" />{t('add')}</button>{/if}
            {/snippet}
            {#if owner && vpn.devices.length >= MOST_DEVICES}<div class="px-4 pb-3"><Notice>{t('full')}</Notice></div>{/if}
            <DeviceList {vpn} {now} ondelete={keepFocus} />
          </Section>
        </div>
      {:else}
        <div class="card">
          <EmptyState icon="smartphone" title={t(owner ? 'none' : 'noneOthers')} text={t(owner ? 'noneText' : 'noneOthersText')}>
            {#if owner}<button type="button" class="btn btn-primary" bind:this={first} onclick={() => (adding = true)}><Icon name="plus" />{t('add')}</button>{/if}
          </EmptyState>
        </div>
      {/if}
      <VpnSwitches {vpn} bind:busy />
      <VpnForm {vpn} bind:busy />
    </div>
    {#if adding}<AddDevice {vpn} onclose={close} />{/if}
  {/snippet}
</Load>
