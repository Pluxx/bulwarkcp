<script lang="ts">
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { changes, Draft } from '#lib/draft.svelte.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { changeVpn, isEndpoint, isPort, parseDns, type Vpn } from './vpn.ts';

  const t = messages('vpn.form', {
    title: 'More', text: 'Address, port and name servers. They fit most servers as they are.',
    noEndpoint: 'The panel doesn’t know at which name or address devices find this server. Enter it here first.',
    endpoint: 'Address that devices connect to', endpointHelp: 'A name that leads to this server, or its public IP address.', badEndpoint: 'Enter a name such as vpn.example.com or an IP address, without https:// and without a port.',
    port: 'Port (UDP)', portHelp: 'The panel opens it in its own firewall. A firewall of your provider has to let it through, too.', badPort: 'Enter a number from 1024 to 65535.', portHere: 'You are here through the VPN and would lose this page. To change the port, open the panel another way.',
    dns: 'Name servers of the devices', dnsHelp: 'One or two public IPv4 addresses, for new devices with “All traffic”. 9.9.9.9 is Quad9, a foundation in Switzerland.', badDns: 'Enter one or two IPv4 addresses, such as 9.9.9.9.',
    save: 'Save', nothing: 'Nothing has changed', elsewhere: 'The settings were changed elsewhere since you started editing. Saving would overwrite that.', reload: 'Load the current settings',
    portTitle: 'Change the port of the VPN?', portBody: 'One device loses its connection and needs a new file: delete it and add it again. Or change the port in its WireGuard app, under “Endpoint”.|{count} devices lose their connection and need a new file: delete them and add them again. Or change the port in their WireGuard apps, under “Endpoint”.',
    endpointTitle: 'Change the address of the VPN?', endpointBody: 'Devices that exist go on using the old address. Once that no longer leads to this server they need a new file: delete them and add them again.', change: 'Change',
  });
  let { vpn, busy = $bindable() }: { vpn: Vpn; busy: boolean } = $props();
  const fields = ({ endpoint, port, dns }: Vpn): { endpoint: string; port: number | null; dns: string } => ({ endpoint, port, dns });
  // svelte-ignore state_referenced_locally
  const draft = new Draft(fields(vpn));
  const input = $derived(draft.value);
  $effect.pre(() => draft.follow(fields(vpn)));
  const disabled = $derived(!allowed('setVpn'));

  /** What the change costs the devices there are. True when that is fine. */
  function agreed({ port, endpoint }: { port?: number; endpoint?: string }): boolean | Promise<boolean> {
    const count = vpn.devices.length;
    if (!count || (port === undefined && endpoint === undefined)) return true;
    const body = [port !== undefined && t('portBody', { count }), endpoint !== undefined && t('endpointBody')].filter(Boolean).join(' ');
    return confirmAction({ title: t(port !== undefined ? 'portTitle' : 'endpointTitle'), body, action: t('change'), danger: port !== undefined });
  }
  const form = new Form(async () => {
    const sent = $state.snapshot(input);
    const { port } = sent;
    const endpoint = sent.endpoint.trim().toLowerCase();
    const dns = parseDns(sent.dns);
    if (!form.check({ endpoint: !isEndpoint(endpoint) && t('badEndpoint'), port: !isPort(port) ? t('badPort') : vpn.current > 0 && port !== vpn.port && t('portHere'), dns: !dns && t('badDns') })) return;
    const change = changes({ endpoint: vpn.endpoint, port: vpn.port, dns: vpn.dns }, { endpoint, port: port!, dns: dns! });
    if (!Object.keys(change).length) return toast(t('nothing'));
    if (!(await agreed(change))) return;
    busy = true;
    try {
      await changeVpn(change, () => draft.saved(sent));
    } finally {
      busy = false;
    }
  }, ['endpoint', 'port', 'dns']);
</script>

<Section title={t('title')} text={t('text')} folded reveal={!vpn.endpoint || ['endpoint', 'port', 'dns'].some((name) => form.field(name))}>
  <form class="grid gap-4 p-4" novalidate onsubmit={form.submit}>
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    {#if draft.elsewhere}<Notice type="warning">{t('elsewhere')} <button type="button" class="link" onclick={() => draft.reset()}>{t('reload')}</button></Notice>{/if}
    {#if !vpn.endpoint}<Notice type="warning">{t('noEndpoint')}</Notice>{/if}
    <TextField label={t('endpoint')} help={t('endpointHelp')} bind:value={input.endpoint} class="max-w-sm" maxlength={253} autocomplete="off" autocapitalize="off" spellcheck={false} {disabled} error={form.field('endpoint')} />
    <TextField label={t('port')} help={t('portHelp')} type="number" min={1024} max={65535} bind:value={input.port} class="max-w-sm" {disabled} error={form.field('port')} />
    <TextField label={t('dns')} help={t('dnsHelp')} bind:value={input.dns} class="max-w-sm" maxlength={100} autocomplete="off" spellcheck={false} {disabled} error={form.field('dns')} />
    {#if !disabled}<div><SubmitButton label={t('save')} busy={form.busy} disabled={busy && !form.busy} /></div>{/if}
  </form>
</Section>
