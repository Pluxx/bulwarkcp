<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import type { Schemas } from '#lib/api/types.ts';
  import { onSample } from '#lib/features/monitoring/history.svelte.ts';
  import { hardwareOptions } from '#lib/features/system/queries.ts';
  import { bytes, dateTime, metric, number, period } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import TrafficUse from '#lib/features/monitoring/TrafficUse.svelte';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import type { IconName } from '#lib/ui/icons.ts';
  import Load from '#lib/ui/Load.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import UsageBar from '#lib/ui/UsageBar.svelte';
  import { refresh } from './refresh.svelte.ts';

  const t = messages('overview.hardware', {
    title: 'Hardware', cpu: 'Processor', cores: 'one core|{count} cores', threads: 'one thread|{count} threads', sockets: 'one socket|{count} sockets', upTo: 'up to {speed} GHz', temperature: 'Temperature', none: 'N/A', noSensor: 'This server reports no temperature, which is normal for virtual servers.',
    memory: 'Memory', slots: '{used} of {total} slots', used: '{used} of {total} used', swap: 'Swap', noSwap: 'None', typeUnknown: 'Type not reported',
    disks: 'Disks', diskCount: 'one disk|{count} disks', nvme: 'NVMe SSD', ssd: 'SSD', hdd: 'Hard disk', virtual: 'Virtual disk', raid: 'RAID', usageUnknown: 'Usage unknown', health: 'Disk health',
    system: 'System', kernel: 'Kernel', machine: 'Machine', virtualMachine: 'Virtual server', uptime: 'Running for {time}, since {date}', network: 'Network', offline: 'not connected', unknown: 'Unknown',
  });
  const query = createQuery(hardwareOptions);
  /** What the charts below ask for; the rest is read every minute. */
  let live = $state.raw<Record<string, number>>({});
  $effect(() => {
    if (!refresh.every) return;
    const off = onSample(refresh.every, (_, values) => {
      if ('memory.used' in values || 'temp.cpu' in values) live = values;
    });
    return () => {
      off();
      live = {};
    };
  });
  /** Live samples hold shares in percent. */
  const usedNow = (id: string, used: number, total: number) => (id in live ? (live[id]! / 100) * total : used);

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
  /** Equal disks together: "2 × NVMe SSD 954 GiB · 1 × Hard disk 7.28 TiB · RAID1". */
  function kinds(disks: Schemas['Disk'][]): string {
    const found = new Map<string, number>();
    for (const { type, bytes: size } of physical(disks)) found.set(`${t(type)} ${bytes(size)}`, (found.get(`${t(type)} ${bytes(size)}`) ?? 0) + 1);
    const raids = new Set(disks.filter(({ type }) => type === 'raid').map(({ model }) => model || t('raid')));
    return [...[...found].map(([text, count]) => `${count} × ${text}`), ...raids].map((text) => text.replaceAll(' ', '\u00a0')).join(' · ');
  }
  /** One line for each disk; those of a RAID share its line. */
  const drives = ({ disks, spaces }: Schemas['Hardware']) =>
    disks.filter(({ raids }) => !raids.some((raid) => disks.some(({ name }) => name === raid))).map((disk) => {
      const members = disks.filter(({ raids }) => raids.includes(disk.name));
      const own = spaces.filter((space) => space.disk === disk.name);
      const sum = (key: 'used' | 'total') => own.reduce((all, space) => all + space[key], 0);
      const hottest = Math.max(0, ...[disk, ...members].map(({ temperature }) => temperature ?? 0));
      return {
        name: disk.name, used: sum('used'), total: sum('total'),
        note: hottest > 0 ? metric(hottest, 'celsius').replace(' ', '\u00a0') : '',
        details: [...(members.length ? members : [disk]).map(({ name, model }) => [name, model].filter(Boolean).join(' ')), ...(own.length > 1 ? own.map((space) => `${space.path} ${t('used', { used: bytes(space.used), total: bytes(space.total) })}`) : [])].join(', '),
      };
    });
  const speed = (mbps: number) => (mbps >= 1000 ? `${number(mbps / 1000, 1)} Gbit/s` : `${mbps} Mbit/s`);
</script>

{#snippet block(icon: IconName, label: string, headline: string)}
  <h3 class="flex items-center gap-1.5 text-xs text-muted"><Icon name={icon} class="size-3.5" />{label}</h3>
  <p class="mt-0.5 text-[15px] font-semibold break-words">{headline}</p>
{/snippet}
{#snippet drive(label: string, note: string, details: string)}<span class="min-w-0 truncate"><span class="font-mono">{label}</span>{#if note}<span class="ms-1.5 text-muted">{note}</span>{/if}{#if details}<span class="sr-only">, {details}</span>{/if}</span>{/snippet}
{#snippet usage(label: string, used: number, total: number, note = '', details = '')}
  <div class="mt-2" title={details || undefined}>
    <p class="flex justify-between gap-3 text-xs">{@render drive(label, note, details)}<span class="shrink-0 text-muted tabular-nums">{t('used', { used: bytes(used), total: bytes(total) })}</span></p>
    <UsageBar {label} {used} {total} />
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
            {#if cpu.temperature}<span class="font-medium tabular-nums">{metric(live['temp.cpu'] ?? cpu.temperature, 'celsius')}</span>{:else}<span title={t('noSensor')}>{t('none')}<span class="sr-only">. {t('noSensor')}</span></span>{/if}
          </p>
        </div>
        <div class="min-w-0">
          {@render block('memory', t('memory'), bytes(memory.total))}
          {#each modules(hardware) as module (module)}<p class="text-xs text-muted">{module}</p>{:else}<p class="text-xs text-muted">{t('typeUnknown')}</p>{/each}
          {#if modules(hardware).length}<p class="text-xs text-muted">{t('slots', { used: memory.modules.length, total: memory.slots })}{memory.ecc ? ' · ECC' : ''}</p>{/if}
          {@render usage(t('memory'), usedNow('memory.used', memory.used, memory.total), memory.total)}
          {#if memory.swap_total}{@render usage(t('swap'), usedNow('swap.used', memory.swap_used, memory.swap_total), memory.swap_total)}{:else}<p class="mt-2 text-xs text-muted">{t('swap')}: {t('noSwap')}</p>{/if}
        </div>
        {#if disks.length || spaces.length}
          <div class="min-w-0">
            {@render block('hard-drive', t('disks'), `${t('diskCount', { count: real.length })}, ${bytes(real.reduce((sum, disk) => sum + disk.bytes, 0))}`)}
            <p class="text-xs text-muted">{kinds(disks)}</p>
            {#each drives(hardware) as { name, used, total, note, details } (name)}
              {#if total}{@render usage(name, used, total, note, details)}{:else}<p class="mt-2 flex justify-between gap-3 text-xs" title={details || undefined}>{@render drive(name, note, details)}<span class="shrink-0 text-muted">{t('usageUnknown')}</span></p>{/if}
            {/each}
            {#each spaces.filter((space) => !disks.some(({ name }) => name === space.disk)) as space (space.path)}{@render usage(`${space.path} (${space.file_system})`, space.used, space.total)}{/each}
            {#if allowed('listDiskHealth')}<p class="mt-2 text-xs"><a class="link" href="/monitoring/disks">{t('health')}</a></p>{/if}
          </div>
        {/if}
        <div class="min-w-0">
          {@render block('server', t('system'), hardware.os)}
          <dl class="mt-1 space-y-1 text-xs">
            {@render fact(t('kernel'), `${hardware.kernel}, ${hardware.arch}`)}
            {@render fact(t('machine'), [hardware.virtual && t('virtualMachine'), hardware.machine].filter(Boolean).join(', ') || t('unknown'))}
            {#each networks as card (card.name)}{@render fact(`${t('network')} ${card.name}`, card.up ? (card.mbps ? speed(card.mbps) : t('unknown')) : t('offline'))}{/each}
          </dl>
          {#if allowed('getServerTraffic')}<TrafficUse />{/if}
        </div>
      </div>
    {/snippet}
  </Load>
</Section>
