<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import Command from '#lib/ui/Command.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import { commandsFor, type Vpn } from './vpn.ts';

  const t = messages('vpn.warnings', {
    port_closed: 'Another firewall closes the port of the VPN', port_closedText: 'Devices can’t connect until UDP port {port} is open. If it is ufw, run this on the server:', provider: 'If your provider has a firewall of its own, open the UDP port there, too. The panel can’t see that one.',
    forward_dropped: 'Another firewall keeps devices from the internet', forward_droppedText: 'Devices with “All traffic” reach this server, but no websites. The panel doesn’t change the firewall of another program. Run the command that fits on the server.',
    ufw: 'If it is ufw:', docker: 'If it is Docker, again after each restart of the server:',
    network_taken: 'Another network of this server has the same addresses', network_takenText: 'Both use {network}, so devices may not reach the server. Delete all devices, then switch the VPN off and on again under Settings, Features: it takes a free network, and you add the devices again.',
    other_route: 'Answers to devices take a wrong way', other_routeText: 'Another program on this server, often a second VPN, sends them elsewhere. Look at the routes it sets for {network}, or stop it, and check again.',
    address_unknown: 'Devices won’t reach the panel by its name', address_unknownText: 'This server has no public IPv4 address of its own, as behind a router or in some cloud networks, and the panel doesn’t know which one leads here. Enter it under Settings, “Public addresses of this server”. Then delete the devices and add them again. Until then, use the SSH tunnel.',
    again: 'Check again',
  });
  let { vpn, checking, oncheck }: { vpn: Vpn; checking: boolean; oncheck: () => void } = $props();
  const port = $derived(String(vpn.port)); // no separator for thousands
  const commands = $derived(commandsFor(vpn.port));
</script>

{#each vpn.warnings as warning (warning)}
  <Notice type="warning">
    <h2 class="font-medium">{t(warning)}</h2>
    {#if warning === 'port_closed'}
      <p class="mb-2">{t('port_closedText', { port })}</p>
      <Command value={commands.port} />
      <p class="mt-2">{t('provider')}</p>
    {:else if warning === 'forward_dropped'}
      <p>{t('forward_droppedText')}</p>
      <p class="mt-2 mb-1">{t('ufw')}</p>
      <Command value={commands.ufw} />
      <p class="mt-2 mb-1">{t('docker')}</p>
      <Command value={commands.docker} />
    {:else}
      <p>{t(`${warning}Text`, { network: vpn.network })}</p>
    {/if}
  </Notice>
{/each}
{#if vpn.warnings.length}
  <div class="-mt-1"><button type="button" class="btn btn-sm" aria-busy={checking} onclick={oncheck}><Icon name={checking ? 'loader' : 'refresh'} class={checking ? 'spin' : ''} />{t('again')}</button></div>
{/if}
