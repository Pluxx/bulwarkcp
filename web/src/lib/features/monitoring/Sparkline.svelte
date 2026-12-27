<script lang="ts">
  import { curve } from './series.ts';

  /** Shape of the last hour, without axes: the number next to it carries the meaning. */
  let { values, max }: { values: readonly (number | null)[]; max?: number } = $props();
  const path = $derived.by(() => {
    const top = max ?? Math.max(...values.map((v) => v ?? 0), 1e-9);
    return curve(values.map((v) => (v === null ? null : 23 - (Math.min(v, top) / top) * 22)), 100 / Math.max(values.length - 1, 1));
  });
</script>

<svg viewBox="0 0 100 24" preserveAspectRatio="none" class="h-6 w-full" aria-hidden="true"><path d={path} fill="none" stroke="var(--mon-1)" stroke-width="1.5" vector-effect="non-scaling-stroke" /></svg>
