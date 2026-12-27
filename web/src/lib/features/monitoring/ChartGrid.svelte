<script lang="ts">
  import type { Snippet } from 'svelte';
  import { widthOf } from '#lib/ui/width.ts';
  import { spans, type ChartSpec } from './series.ts';

  /** Charts in rows without a hole. `columns` is the most that fit side by side. */
  let { charts, columns, chart }: { charts: ChartSpec[]; columns: number; chart: Snippet<[ChartSpec]> } = $props();
  let width = $state(0);
  const measure = widthOf((now) => (width = now));
  const layout = $derived(spans([charts.length], Math.min(columns, Math.max(1, Math.floor(width / 285))))[0]!);
</script>

<div class="grid grid-cols-12 gap-3" {@attach measure}>
  {#each charts as spec, i (spec.key)}<div class="grid min-w-0" style:grid-column="span {layout[i]}">{@render chart(spec)}</div>{/each}
</div>
