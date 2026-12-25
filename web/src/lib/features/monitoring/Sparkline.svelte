<script lang="ts">
  /** Shape of the last hour, without axes: the number next to it carries the meaning. */
  let { values, max }: { values: readonly (number | null)[]; max?: number } = $props();
  const path = $derived.by(() => {
    const top = max ?? Math.max(...values.map((v) => v ?? 0), 1e-9);
    const step = 100 / Math.max(values.length - 1, 1);
    let pen = 'M';
    return values.map((v, i) => {
      if (v === null) return ((pen = 'M'), '');
      const point = `${pen}${(i * step).toFixed(1)} ${(23 - (Math.min(v, top) / top) * 22).toFixed(1)}`;
      pen = 'L';
      return point;
    }).join('');
  });
</script>

<svg viewBox="0 0 100 24" preserveAspectRatio="none" class="h-6 w-full" aria-hidden="true"><path d={path} fill="none" stroke="var(--mon-1)" stroke-width="1.5" vector-effect="non-scaling-stroke" /></svg>
