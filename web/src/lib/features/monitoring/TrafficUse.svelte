<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { traffic } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import UsageBar from '#lib/ui/UsageBar.svelte';
  import { trafficOptions } from './queries.ts';

  const t = messages('monitoring.trafficUse', { label: 'Traffic this month', of: '{used} of {total}' });
  /** The traffic of the running month on one line. Nothing while nobody counts it. */
  const query = createQuery(trafficOptions);
</script>

{#if query.data?.plan.enabled}
  {const { used, plan } = $derived(query.data)}
  <div class="mt-2">
    <p class="flex justify-between gap-3 text-xs"><a class="link" href="/monitoring#traffic">{t('label')}</a><span class="shrink-0 text-muted tabular-nums">{plan.limit_gb ? t('of', { used: traffic(used), total: traffic(plan.limit_gb * 1e9) }) : traffic(used)}</span></p>
    {#if plan.limit_gb}<UsageBar label={t('label')} {used} total={plan.limit_gb * 1e9} />{/if}
  </div>
{/if}
