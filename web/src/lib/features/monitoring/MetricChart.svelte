<script lang="ts">
  import { untrack } from 'svelte';
  import { metric, dateTime } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { theme } from '#lib/theme.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Popover from '#lib/ui/Popover.svelte';
  import Rolling from '#lib/ui/Rolling.svelte';
  import { amount } from './causes.ts';
  import { explained, last, linesOf, MAX_LINES, summary, type ChartSpec, type Columns } from './series.ts';
  import { unitName } from './texts.ts';
  import type { LineChart } from './uplot.ts';

  const t = messages('monitoring.chart', {
    highest: 'highest', average: 'average', lowest: 'lowest',
    table: 'Show {title} as a table', name: 'Name', latest: 'Latest', min: 'Lowest', mean: 'Average', max: 'Highest', about: 'What {title} means', unit: 'Unit: {unit}', many: 'With more than four lines, the chart shows the highest, the average and the lowest.', noData: 'No data in this period',
    high: 'High', summary: '{title}, latest {latest}, lowest {min}, highest {max}',
  });
  type Props = { spec: ChartSpec; data: Columns; sync?: string; /** Leads to what causes the values. */ cause?: { href: string; label: string } | undefined };
  /** One small chart of the grid. The chart is only created while it is near the visible part of the page. */
  let { spec, data, sync = 'metrics', cause }: Props = $props();

  const HEIGHT = 148;
  const id = $props.id();
  let asTable = $state(false);
  let hovered = $state<number | null>(null);
  const lines = $derived(linesOf(spec, data, { highest: t('highest'), average: t('average'), lowest: t('lowest') }));
  const about = $derived(explained(spec));
  const single = $derived(lines.length === 1);
  const valueAt = (values: (number | null)[]) => (hovered === null ? last(values) : (values[hovered] ?? null));
  const show = (value: number | null) => (value === null ? '–' : metric(value, spec.unit));
  const peak = $derived(Math.max(...lines.map((line) => last(line.values) ?? -Infinity)));
  const empty = $derived(lines.every((line) => last(line.values) === null));

  const spoken = $derived.by(() => lines.map((line) => {
    const s = summary(line.values);
    const title = `${spec.title} ${line.label}`.trim();
    return s ? t('summary', { title, latest: show(s.latest), min: show(s.min), max: show(s.max) }) : `${title}: ${t('noData')}`;
  }).join('. '));

  const COLORS = ['bg-(--mon-1)', 'bg-(--mon-2)', 'bg-(--mon-3)', 'bg-(--mon-4)'];

  function draw(host: HTMLElement) {
    let near = $state(false);
    const watcher = new IntersectionObserver(([entry]) => (near = entry!.isIntersecting), { rootMargin: '300px' });
    watcher.observe(host);
    $effect(() => {
      if (!near) return;
      const count = untrack(() => lines.length); // new values must not build the chart anew; more lines do, see {#key}
      let gone = false;
      let made = $state.raw<LineChart>();
      // The chart measures and draws its labels once, so the font has to be there.
      void Promise.all([import('./uplot.ts'), document.fonts.ready]).then(([{ createChart }]) => {
        if (gone) return;
        made = createChart(host, {
          lines: count, unit: spec.unit, max: spec.max, warn: spec.warn, height: HEIGHT, sync,
          onhover: (index) => (hovered = index),
        });
      });
      $effect(() => made?.setData(data.at, lines.map((line) => line.values)));
      $effect(() => {
        void theme.current;
        made?.redraw();
      });
      return () => {
        gone = true;
        made?.destroy();
      };
    });
    return () => watcher.disconnect();
  }
</script>

<div class="metric card min-w-0 p-4" role="group" aria-labelledby="{id}-title">
  <div class="mb-1 flex h-6 items-center gap-2">
    <h3 id="{id}-title" class="min-w-0 truncate text-[13px] font-semibold" title={spec.title}>{spec.title}</h3>
    <Popover class="btn btn-ghost btn-sm btn-icon -ms-1.5" align="start" label={t('about', { title: spec.title })}>
      {#snippet trigger()}<Icon name="info" />{/snippet}
      {#snippet children()}
        <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
        <div class="grid w-72 max-w-full gap-2 p-3 text-[13px]" role="group" aria-label={t('about', { title: spec.title })} tabindex="0">
          {#each about as { name, help } (name)}<p>{#if name}<strong class="font-semibold">{name}:</strong>{' '}{/if}{help}</p>{/each}
          {#if spec.metrics.length > MAX_LINES}<p class="text-muted">{t('many')}</p>{/if}
          <p class="text-muted">{t('unit', { unit: unitName(spec.unit) })}</p>
        </div>
      {/snippet}
    </Popover>
    {#if spec.warn !== undefined && peak >= spec.warn}<span class="badge badge-warning"><Icon name="triangle-alert" />{t('high')}</span>{/if}
    <span class="ms-auto text-xs whitespace-nowrap text-subtle">{hovered !== null && data.at[hovered] ? dateTime(data.at[hovered]!) : ''}</span>
    <button type="button" class="btn btn-ghost btn-sm btn-icon -me-1.5" aria-pressed={asTable} aria-label={t('table', { title: spec.title })} title={t('table', { title: spec.title })} onclick={() => (asTable = !asTable)}>
      <Icon name="table" />
    </button>
  </div>
  <div class="mb-2 flex h-9 items-end gap-4">
    {#if single}
      {const value = $derived(valueAt(lines[0]!.values))}
      <span class="text-[24px] leading-8 font-semibold tracking-tight whitespace-nowrap"><Rolling text={value === null ? '–' : hovered === null ? amount(value, spec) : show(value)} still={hovered !== null} /></span>
    {:else}
      {#each lines as line, i (i)}
        <p class="min-w-0 text-xs leading-4.5">
          <span class="flex items-center gap-1 text-muted"><span class="h-0.5 w-2.5 shrink-0 {COLORS[i]}"></span><span class="truncate" title={line.label}>{line.label}</span></span>
          <span class="block truncate text-[13px] font-semibold"><Rolling text={show(valueAt(line.values))} still={hovered !== null} /></span>
        </p>
      {/each}
    {/if}
  </div>
  {#if asTable}
    <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
    <div class="h-[148px] overflow-auto" role="region" aria-labelledby="{id}-title" tabindex="0">
      <table class="table-grid">
        <thead><tr><th scope="col">{t('name')}</th><th scope="col" class="num">{t('latest')}</th><th scope="col" class="num">{t('min')}</th><th scope="col" class="num">{t('mean')}</th><th scope="col" class="num">{t('max')}</th></tr></thead>
        <tbody>
          {#each spec.metrics as item, i (item.id)}
            {const s = $derived(summary(data.series[item.id] ?? []))}
            <tr>
              <th scope="row" class="static bg-transparent font-normal">{spec.labels[i] || item.title}</th>
              <td class="num">{show(s?.latest ?? null)}</td><td class="num">{show(s?.min ?? null)}</td><td class="num">{show(s?.average ?? null)}</td><td class="num">{show(s?.max ?? null)}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {:else}
    <p class="sr-only">{spoken}</p>
    <div class="relative h-[148px]" aria-hidden="true">
      {#if empty}<p class="absolute inset-0 z-1 grid place-content-center text-xs text-subtle">{t('noData')}</p>{/if}
      {#key `${spec.key} ${lines.length}`}<div class="h-full overflow-hidden" {@attach draw}></div>{/key}
    </div>
  {/if}
  {#if cause}<p class="mt-1 text-xs"><a class="link inline-block py-1" href={cause.href}>{cause.label}</a></p>{/if}
</div>

<style>
  .metric :global(canvas) { animation: o-wipe 1.2s var(--o-ease-both); }
  .metric :global(.u-hz .u-cursor-x) { border-right: 1px solid var(--o-muted); }
  .metric :global(.u-hz .u-cursor-y) { display: none; }
</style>
