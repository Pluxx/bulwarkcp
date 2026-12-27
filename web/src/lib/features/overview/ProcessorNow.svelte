<script lang="ts">
  import { metricHistory } from '#lib/features/monitoring/history.svelte.ts';
  import { averageOf, last } from '#lib/features/monitoring/series.ts';
  import { metric } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Rolling from '#lib/ui/Rolling.svelte';
  import UsageBar from '#lib/ui/UsageBar.svelte';

  const t = messages('overview.processor', {
    load: 'Load', temperature: 'Temperature', none: 'N/A', noSensor: 'This server reports no temperature, which is normal for virtual servers.', average: '{value} on average in 30 minutes',
  });
  /** `temperature` is the last one read with the hardware, `live` the newest samples. */
  let { temperature, live }: { temperature: number | undefined; live: Record<string, number> } = $props();
  const SPAN = 30 * 60;
  const history = metricHistory(() => ({ hours: 1, ids: temperature ? ['cpu.used', 'temp.cpu'] : ['cpu.used'], enabled: allowed('getMetrics') }));
  const load = $derived(live['cpu.used'] ?? last(history.data?.series['cpu.used']));
  const average = $derived(history.data ? averageOf(history.data, 'temp.cpu', SPAN) : null);
</script>

{#if load !== null}
  <div class="mt-2">
    <p class="text-xs">{t('load')}</p>
    <UsageBar label={t('load')} used={load} total={100} />
  </div>
{/if}
<p class="mt-2 flex items-center gap-1.5 text-xs">
  <Icon name="thermometer" class="size-3.5 text-muted" /><span class="text-muted">{t('temperature')}</span>
  {#if temperature}<span class="font-medium"><Rolling text={metric(live['temp.cpu'] ?? temperature, 'celsius')} /></span>{:else}<span title={t('noSensor')}>{t('none')}<span class="sr-only">. {t('noSensor')}</span></span>{/if}
</p>
{#if temperature && average !== null}<p class="ps-5 text-xs text-muted tabular-nums">{t('average', { value: metric(average, 'celsius') })}</p>{/if}
