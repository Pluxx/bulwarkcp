<script lang="ts">
  import { number } from '#lib/format.ts';

  /** How much of something is in use. From 90 % on it is a warning. */
  let { label, used, total, class: classes = '' }: { label: string; used: number; total: number; class?: string } = $props();
  const share = $derived(total > 0 ? (used / total) * 100 : 0);
  const filled = $derived(Math.min(100, Math.max(0, share)));
  const text = $derived(`${number(share)} %`);
</script>

<div class="fill-bar {share >= 90 ? 'is-high' : ''} {classes}" role="meter" aria-label={label} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(filled)} aria-valuetext={text}>
  <span aria-hidden="true">{text}</span><span aria-hidden="true" style:clip-path="inset(0 {100 - filled}% 0 0)">{text}</span>
</div>
