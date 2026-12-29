<script lang="ts">
  import { dateTime } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import { tip } from '#lib/ui/tip.ts';
  import { shareOf, type Usage } from './usage.ts';

  const t = messages('coding.meters', { resets: 'Resets {time}', high: 'Almost used up', critical: 'Nearly nothing left' });
  let { usage }: { usage: Usage[] } = $props();
</script>

{#each usage as one, i (i)}
  {const share = $derived(shareOf(one))}
  {const level = $derived(one.percent >= 95 ? 'critical' : one.percent >= 80 ? 'high' : undefined)}
  {const note = $derived([level && t(level), one.resets_at ? t('resets', { time: dateTime(one.resets_at) }) : ''].filter(Boolean).join('. '))}
  <span class="inline-flex items-center gap-1 text-xs tabular-nums {level === 'critical' ? 'text-danger' : level ? 'text-warning' : 'text-muted'}" role="meter" aria-label={share} aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.min(100, one.percent)} aria-valuetext={[share, note].filter(Boolean).join('. ')} {...tip(note)}>
    {#if level}<Icon name={level === 'critical' ? 'circle-alert' : 'triangle-alert'} class="size-3.5" />{/if}
    <span>{share}</span>
    <span class="h-1.5 w-10 overflow-hidden rounded-sm bg-surface-3" aria-hidden="true"><span class="block h-full bg-current" style:width="{Math.min(100, one.percent)}%"></span></span>
  </span>
{/each}
