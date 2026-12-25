<script lang="ts">
  import { parseSources } from '#lib/features/firewall/rules.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { movePort, type Port } from './stack.ts';
  import { portName, reach } from './words.ts';

  const t = messages('docker.ports', {
    title: 'Ports', port: 'Port on the server', inside: 'Port {port}/{protocol} in the container', insideOf: '{label}: port {port}/{protocol} in the container', open: 'Open to the internet', openOf: 'Open port {port} to the internet', sources: 'Only for these addresses', sourcesHelp: 'Separated by commas. Empty means everyone.',
    unfixed: 'Docker picks a new number at each start, so this port can’t be opened. To open it, set a fixed port in the Compose file, such as “{example}”.',
    http: 'Reachable only on this server. To give it a domain and a certificate, create a site of the kind “Proxy” for this port.', none: 'This stack publishes no ports.', fixed: 'The Compose file decides which ports are published. Here you decide which of them are open.', forget: 'Remove port {port}', forgetHelp: 'Remove a port here when the Compose file no longer publishes it.',
  });
  /** `fixed`: the numbers come from a Compose file. */
  let { ports = $bindable(), fixed = false, error }: { ports: Port[]; fixed?: boolean; error?: string } = $props();
</script>

<fieldset>
  <legend class="text-[15px] font-semibold">{t('title')}</legend>
  {#if fixed && ports.length}<p class="help mb-2">{t('fixed')} {t('forgetHelp')}</p>{/if}
  {#if error}<p class="mb-2 flex items-start gap-1 text-xs text-danger" role="alert"><Icon name="circle-alert" class="mt-px size-3.5" />{error}</p>{/if}
  {#if !ports.length}<p class="text-[13px] text-muted">{t('none')}</p>{/if}
  <ul class="divide-y divide-border">
    {#each ports as port, i (`${port.container_port}/${port.protocol}/${i}`)}
      <li class="grid items-start gap-x-4 gap-y-2 py-3 first:pt-1 sm:grid-cols-[11rem_1fr]">
        {#if fixed}
          <div class="flex items-center gap-1">
            <span class="font-mono text-[13px]">{portName(port)}</span>
            <button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('forget', { port: portName(port) })} title={t('forget', { port: portName(port) })} onclick={() => (ports = ports.filter((item) => item !== port))}><Icon name="x" /></button>
          </div>
        {:else}
          <TextField label={t('port')} help={t(port.label ? 'insideOf' : 'inside', { label: port.label ?? '', port: String(port.container_port), protocol: port.protocol.toUpperCase() })} type="number" min="1024" max="65535" mono value={port.port} onchange={(event) => { const next = event.currentTarget.valueAsNumber; if (next) ports = movePort(ports, i, next); }} />
        {/if}
        <div class="grid gap-2 sm:pt-5">
          {#if fixed && port.port === 0}
            <p class="text-[13px] text-muted">{t('unfixed', { example: `${port.container_port < 1024 ? port.container_port + 8000 : port.container_port}:${port.container_port}${port.protocol === 'udp' ? '/udp' : ''}` })}</p>
          {:else if port.http}
            <p class="text-[13px] text-muted">{fixed ? reach(port) : t('http')}</p>
          {:else}
            <Checkbox label={ports.length > 1 ? t('openOf', { port: portName(port) }) : t('open')} bind:checked={ports[i]!.open} />
            {#if port.open}
              <TextField label={t('sources')} help={t('sourcesHelp')} mono autocomplete="off" spellcheck={false} placeholder="203.0.113.0/24" value={port.sources?.join(', ') ?? ''} onchange={(event) => (ports[i]!.sources = parseSources(event.currentTarget.value))} />
            {/if}
          {/if}
        </div>
      </li>
    {/each}
  </ul>
</fieldset>
