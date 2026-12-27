<script lang="ts">
  import { last, type Columns, type Metric } from '#lib/features/monitoring/series.ts';
  import { metric as amount, number } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Rolling from '#lib/ui/Rolling.svelte';

  const t = messages('overview.virtual', {
    title: 'Signs of a shared or overloaded host', steal: 'Taken by the host', memory: 'Everything waits for memory', disks: 'Everything waits for disks', killed: 'Ended for lack of memory', swap: 'Swap traffic', latency: 'Time per disk access', firewall: 'Firewall table used', repeated: 'Repeated packets', hour: 'in the last hour',
  });
  /** Metrics that the server marks because it is a virtual one. */
  let { metrics, data }: { metrics: Metric[]; data: Columns } = $props();

  type Tile = { label: string; fits: (id: string) => boolean; value: (values: (number | null)[][]) => number | null; note?: string; whole?: boolean };
  const latest = (join: (values: number[]) => number) => (all: (number | null)[][]) => {
    const known = all.map(last).filter((value) => value !== null);
    return known.length ? join(known) : null;
  };
  const highest = latest((values) => Math.max(...values));
  /** The metric is a rate: this makes it a number again. */
  const counted = (all: (number | null)[][]) =>
    Math.round(all.flat().reduce<number>((sum, value, i) => sum + (value ?? 0) * (i ? data.at[i]! - data.at[i - 1]! : 0), 0));
  const TILES: Tile[] = [
    { label: t('steal'), fits: (id) => id === 'cpu.steal', value: highest },
    { label: t('memory'), fits: (id) => id === 'pressure.memory.full', value: highest },
    { label: t('disks'), fits: (id) => id === 'pressure.io.full', value: highest },
    { label: t('killed'), fits: (id) => id === 'memory.oom_kills', value: counted, note: t('hour'), whole: true },
    { label: t('swap'), fits: (id) => id === 'swap.in' || id === 'swap.out', value: latest((values) => values.reduce((a, b) => a + b, 0)) },
    { label: t('latency'), fits: (id) => /\.(read|write)_time$/.test(id), value: highest },
    { label: t('firewall'), fits: (id) => id === 'conntrack.used', value: highest },
    { label: t('repeated'), fits: (id) => id === 'tcp.retransmits', value: highest },
  ];
  const tiles = $derived(
    TILES.flatMap(({ label, fits, value: read, note, whole }) => {
      const own = metrics.filter(({ id }) => fits(id));
      if (!own.length) return [];
      const value = read(own.map(({ id }) => data.series[id] ?? []));
      const { unit, warn, help } = own[0]!;
      return [{ label, note, help, text: value === null ? '–' : whole ? number(value) : amount(value, unit), bad: value !== null && (whole ? value > 0 : warn !== undefined && value >= warn) }];
    }),
  );
</script>

<h3 class="mt-4 mb-2 text-[13px] font-medium text-muted">{t('title')}</h3>
<dl class="card grid grid-cols-2 gap-x-4 gap-y-3 px-4 py-3 md:grid-cols-4">
  {#each tiles as { label, note, help, text, bad } (label)}
    <div class="min-w-0" title={help}>
      <dt class="text-xs break-words hyphens-auto text-muted">{label}</dt>
      <dd class="mt-0.5 flex flex-wrap items-center gap-x-1.5 {bad ? 'text-warning' : ''}">
        {#if bad}<Icon name="triangle-alert" class="size-3.5" />{/if}<span class="text-[15px] font-semibold whitespace-nowrap"><Rolling {text} /></span>
        {#if note}<span class="text-xs text-muted">{note}</span>{/if}
        {#if help}<span class="sr-only">. {help}</span>{/if}
      </dd>
    </div>
  {/each}
</dl>
