<script lang="ts">
  import Icon from '#lib/ui/Icon.svelte';
  import type { IconName } from '#lib/ui/icons.ts';
  import { amount } from './causes.ts';
  import Sparkline from './Sparkline.svelte';
  import { last, type Columns, type Metric } from './series.ts';

  /** The most important metric of each group: value and shape at a glance. */
  let { catalog, data }: { catalog: Metric[]; data: Columns } = $props();
  const ICONS: Partial<Record<Metric['group'], IconName>> = { cpu: 'cpu', memory: 'memory', disk: 'hard-drive', network: 'network', temperature: 'thermometer', power: 'power' };
  const tiles = $derived(
    Object.entries(ICONS).flatMap(([group, icon]) => {
      const own = catalog.filter((m) => m.group === group && m.enabled);
      const main = own.find((m) => m.default) ?? own[0];
      return main ? [{ main, icon, values: data.series[main.id] ?? [] }] : [];
    }),
  );
</script>

<dl class="card grid grid-cols-[repeat(auto-fit,minmax(min(100%,11.5rem),1fr))]">
  {#each tiles as { main, icon, values } (main.id)}
    {const value = $derived(last(values))}
    <div class="min-w-0 px-4 py-3">
      <dt class="flex items-center gap-1.5 text-xs text-muted"><Icon name={icon} class="size-3.5" /><span class="truncate">{main.title}</span></dt>
      <dd class="mt-0.5 flex flex-wrap items-center gap-x-3">
        <span class="text-base font-semibold tracking-tight sm:text-[18px] whitespace-nowrap tabular-nums">{value === null ? '–' : amount(value, main)}</span>
        <span class="min-w-14 flex-1"><Sparkline {values} max={main.max} /></span>
      </dd>
    </div>
  {/each}
</dl>
