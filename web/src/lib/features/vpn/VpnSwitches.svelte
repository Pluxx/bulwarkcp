<script lang="ts">
  import type { Snippet } from 'svelte';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Switch from '#lib/ui/Switch.svelte';
  import { changeVpn, type Vpn } from './vpn.ts';

  const t = messages('vpn.switches', {
    title: 'What devices may do', panel: 'Devices may open the panel', panelText: 'At its usual address and from anywhere, while it stays closed to everybody else. The sign-in stays: a device alone opens nothing.',
    noAddress: 'The panel has no address yet that devices could open.', access: 'Give it one', panelHere: 'You are here through the VPN and would lose this page. To switch this off, open the panel another way.',
    internet: 'Internet through the server', internetText: 'For strange networks, such as the Wi-Fi of a hotel: a device can send all its traffic through this server. Websites then see the address of the server, and it counts towards the server’s traffic.',
    changing: 'Changing…', offTitle: 'Switch off the internet through the server?', offBody: 'One device sends all its traffic here. It has no internet while its tunnel is on. Delete it and add it again with “Only this server”.|{count} devices send all their traffic here. They have no internet while their tunnel is on. Delete them and add them again with “Only this server”.', off: 'Switch off',
  });
  /** `busy`: a change is running, and the next one would start from old settings. */
  let { vpn, busy = $bindable() }: { vpn: Vpn; busy: boolean } = $props();
  let changing = $state<'panel' | 'internet'>();
  const owner = $derived(allowed('setVpn'));
  const here = $derived(vpn.current > 0 && vpn.panel);

  async function change(name: 'panel' | 'internet', on: boolean) {
    const count = vpn.devices.filter(({ everything }) => everything).length;
    if (name === 'internet' && !on && count && !(await confirmAction({ title: t('offTitle'), body: t('offBody', { count }), action: t('off'), danger: true }))) return;
    busy = true;
    await attempt(() => changeVpn({ [name]: on }, () => (changing = name)));
    changing = undefined;
    busy = false;
  }
</script>

{#snippet row(name: 'panel' | 'internet', possible: boolean, reason?: Snippet)}
  <li class="flex items-start gap-4 px-4 py-3">
    <div class="min-w-0 flex-1">
      <h3 class="text-[13px] font-medium">{t(name)}</h3>
      <p class="max-w-prose text-xs text-muted">{t(`${name}Text`)}</p>
      {#if reason}<p class="mt-1 max-w-prose text-xs">{@render reason()}</p>{/if}
    </div>
    {#if changing === name}<span class="flex min-h-6 items-center gap-1.5 text-[13px] text-muted" role="status"><Icon name="loader" class="spin" />{t('changing')}</span>
    {:else}<Switch label={t(name)} checked={vpn[name]} disabled={!owner || busy || !possible} onchange={(on) => change(name, on)} />{/if}
  </li>
{/snippet}
{#snippet noAddress()}{t('noAddress')} {#if allowed('updateSettings')}<a class="link" href="/settings/access">{t('access')}</a>{/if}{/snippet}
{#snippet lost()}{t('panelHere')}{/snippet}

<Section title={t('title')}>
  <ul class="divide-y divide-border border-t border-border">
    {@render row('panel', vpn.panel ? !here : vpn.panel_possible, !vpn.panel_possible ? noAddress : here && owner ? lost : undefined)}
    {@render row('internet', true)}
  </ul>
</Section>
