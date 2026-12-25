<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import type { Schemas } from '#lib/api/types.ts';
  import { hardwareOptions } from '#lib/features/system/queries.ts';
  import { bytes, dateTime, metric, number, period } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import type { IconName } from '#lib/ui/icons.ts';
  import Load from '#lib/ui/Load.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';

  const t = messages('overview.hardware', {
    title: 'Hardware', cpu: 'Processor', cores: 'one core|{count} cores', threads: 'one thread|{count} threads', sockets: 'one socket|{count} sockets', upTo: 'up to {speed} GHz', temperature: 'Temperature', none: 'N/A', noSensor: 'This server reports no temperature, which is normal for virtual servers.',
    memory: 'Memory', slots: '{used} of {total} slots', used: '{used} of {total} used', swap: 'Swap', noSwap: 'None', typeUnknown: 'Type not reported',
    disks: 'Disks', diskCount: 'one disk|{count} disks', nvme: 'NVMe SSD', ssd: 'SSD', hdd: 'Hard disk', virtual: 'Virtual disk', raid: 'RAID',
    system: 'System', kernel: 'Kernel', machine: 'Machine', virtualMachine: 'Virtual server', uptime: 'Running for {time}, since {date}', network: 'Network', offline: 'not connected', unknown: 'Unknown',
  });
  const query = createQuery(hardwareOptions);

  const processor = ({ cpu }: Schemas['Hardware']) =>
    [cpu.sockets > 1 && t('sockets', { count: cpu.sockets }), t('cores', { count: cpu.cores }), t('threads', { count: cpu.threads }), cpu.max_mhz > 0 && t('upTo', { speed: number(cpu.max_mhz / 1000, 1) })].filter(Boolean).join(' · ');
  /** Equal modules together: "2 × 16 GiB DDR5, 4800 MT/s, Samsung". */
  function modules({ memory }: Schemas['Hardware']): string[] {
    const found = new Map<string, number>();
    for (const { bytes: size, type, speed, maker } of memory.modules.filter((m) => m.type)) {
      const text = [`${bytes(size)} ${type}`, speed > 0 && `${speed} MT/s`, maker].filter(Boolean).join(', ');
      found.set(text, (found.get(text) ?? 0) + 1);
    }
    return [...found].map(([text, count]) => `${count} × ${text}`);
  }
  /** In whole days, hours or minutes; read again with the rest every minute. */
  function uptime(since: number): string {
    const seconds = Math.max(60, query.dataUpdatedAt / 1000 - since);
    const unit = [86_400, 3600, 60].find((size) => seconds >= size)!;
    return t('uptime', { time: period(Math.floor(seconds / unit) * unit), date: dateTime(since) });
  }
  /** A RAID is made of the other disks. */
  const physical = (disks: Schemas['Disk'][]) => disks.filter(({ type }) => type !== 'raid');
  const speed = (mbps: number) => (mbps >= 1000 ? `${number(mbps / 1000, 1)} Gbit/s` : `${mbps} Mbit/s`);
</script>

{#snippet block(icon: IconName, label: string, headline: string)}
  <h3 class="flex items-center gap-1.5 text-xs text-muted"><Icon name={icon} class="size-3.5" />{label}</h3>
  <p class="mt-0.5 text-[15px] font-semibold break-words">{headline}</p>
{/snippet}
{#snippet usage(label: string, used: number, total: number)}
  <div class="mt-2">
    <p class="flex justify-between gap-3 text-xs"><span class="min-w-0 truncate font-mono">{label}</span><span class="text-muted tabular-nums">{t('used', { used: bytes(used), total: bytes(total) })}</span></p>
    <progress class="meter" max={total} value={used} aria-label={label}></progress>
  </div>
{/snippet}
{#snippet fact(label: string, value: string)}<div class="flex justify-between gap-3"><dt class="text-muted">{label}</dt><dd class="min-w-0 text-end break-words">{value}</dd></div>{/snippet}

<Section title={t('title')} text={query.data && uptime(query.data.booted_at)}>
  <Load {query}>
    {#snippet loading()}<Skeleton class="m-4 h-56" />{/snippet}
    {#snippet children(hardware)}
      {const { cpu, memory, disks, spaces, networks } = $derived(hardware)}
      {const real = $derived(physical(disks))}
      <div class="grid gap-x-8 gap-y-5 border-t border-border p-4 sm:grid-cols-2 xl:grid-cols-4">
        <div class="min-w-0">
          {@render block('cpu', t('cpu'), cpu.model || hardware.arch)}
          <p class="text-xs text-muted">{processor(hardware)}</p>
          <p class="mt-2 flex items-center gap-1.5 text-xs">
            <Icon name="thermometer" class="size-3.5 text-muted" /><span class="text-muted">{t('temperature')}</span>
            {#if cpu.temperature}<span class="font-medium tabular-nums">{metric(cpu.temperature, 'celsius')}</span>{:else}<span title={t('noSensor')}>{t('none')}<span class="sr-only">. {t('noSensor')}</span></span>{/if}
          </p>
        </div>
        <div class="min-w-0">
          {@render block('memory', t('memory'), bytes(memory.total))}
          {#each modules(hardware) as module (module)}<p class="text-xs text-muted">{module}</p>{:else}<p class="text-xs text-muted">{t('typeUnknown')}</p>{/each}
          {#if modules(hardware).length}<p class="text-xs text-muted">{t('slots', { used: memory.modules.length, total: memory.slots })}{memory.ecc ? ' · ECC' : ''}</p>{/if}
          {@render usage(t('memory'), memory.used, memory.total)}
          {#if memory.swap_total}{@render usage(t('swap'), memory.swap_used, memory.swap_total)}{:else}<p class="mt-2 text-xs text-muted">{t('swap')}: {t('noSwap')}</p>{/if}
        </div>
        <div class="min-w-0">
          {@render block('hard-drive', t('disks'), `${t('diskCount', { count: real.length })}, ${bytes(real.reduce((sum, disk) => sum + disk.bytes, 0))}`)}
          <ul class="space-y-0.5 text-xs">
            {#each disks as disk (disk.name)}
              <li class="break-words"><span class="font-mono">{disk.name}</span> <span class="text-muted">{[t(disk.type), bytes(disk.bytes), disk.model, disk.temperature && metric(disk.temperature, 'celsius').replace(' ', '\u00a0')].filter(Boolean).join(' · ')}</span></li>
            {/each}
          </ul>
          {#each spaces as space (space.path)}{@render usage(`${space.path} (${space.file_system})`, space.used, space.total)}{/each}
        </div>
        <div class="min-w-0">
          {@render block('server', t('system'), hardware.os)}
          <dl class="mt-1 space-y-1 text-xs">
            {@render fact(t('kernel'), `${hardware.kernel}, ${hardware.arch}`)}
            {@render fact(t('machine'), [hardware.virtual && t('virtualMachine'), hardware.machine].filter(Boolean).join(', ') || t('unknown'))}
            {#each networks as card (card.name)}{@render fact(`${t('network')} ${card.name}`, card.up ? (card.mbps ? speed(card.mbps) : t('unknown')) : t('offline'))}{/each}
          </dl>
        </div>
      </div>
    {/snippet}
  </Load>
</Section>
