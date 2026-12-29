<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import type { Schemas } from '#lib/api/types.ts';
  import Sparkline from '#lib/features/monitoring/Sparkline.svelte';
  import { bytes, number } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Section from '#lib/ui/Section.svelte';
  import { fillHours, trafficOptions } from './traffic/requests.ts';
  import { tip } from '#lib/ui/tip.ts';

  const t = messages('sites.traffic', {
    title: 'Traffic, last 24 hours', more: 'By domain and time', openLog: 'Open the log of web server errors', requests: 'Requests', bytes: 'Data sent', errors: 'Server errors', ms: 'Average answer time', msValue: '{ms} ms', path: 'Most requested', pathsText: 'All domains, counted by whole days', count: 'Requests', failed: 'Errors',
    none: 'No requests yet', noneText: 'Requests show up here within an hour, counted from the server’s logs.',
  });
  let { id }: { id: number } = $props();
  const HOURS = 24;
  const query = createQuery(() => trafficOptions(id, HOURS, false));
  type Hour = Schemas['TrafficHour'];
  const sum = (hours: Hour[], value: (hour: Hour) => number) => hours.reduce((total, hour) => total + value(hour), 0);
  const tiles = (hours: Hour[]) => {
    const requests = sum(hours, (h) => h.requests);
    const line = fillHours(hours, HOURS);
    return [
      { label: t('requests'), value: number(requests), line: line.map((h) => h.requests) },
      { label: t('bytes'), value: bytes(sum(hours, (h) => h.bytes)), line: line.map((h) => h.bytes) },
      { label: t('errors'), value: number(sum(hours, (h) => h.s5xx)), href: allowed('getSiteLogs') ? `/sites/${id}/logs?log=error` : undefined, line: line.map((h) => h.s5xx) },
      { label: t('ms'), value: t('msValue', { ms: Math.round(sum(hours, (h) => h.avg_ms * h.requests) / Math.max(requests, 1)) }), line: line.map((h) => h.avg_ms) },
    ];
  };
</script>

<Section title={t('title')}>
  {#snippet actions()}{#if allowed('getSiteRequests')}<a class="link text-[13px]" href="/sites/{id}/traffic">{t('more')}</a>{/if}{/snippet}
  <Load {query} rows={4}>
    {#snippet children({ hours, top_paths })}
      {#if sum(hours, (h) => h.requests) === 0}
        <EmptyState icon="chart" title={t('none')} text={t('noneText')} />
      {:else}
        <dl class="grid grid-cols-2 border-b border-border sm:grid-cols-4">
          {#each tiles(hours) as { label, value, line, href } (label)}
            <div class="min-w-0 px-4 py-2.5"><dt class="truncate text-xs text-muted">{label}</dt><dd class="text-[15px] font-semibold tabular-nums">{#if href}<a class="link" {href} {...tip(t('openLog'))}>{value}</a>{:else}{value}{/if}<Sparkline values={line} /></dd></div>
          {/each}
        </dl>
        <p class="px-4 py-2 text-xs text-muted">{t('path')}: {t('pathsText')}</p>
        <table class="table-grid" aria-label={t('path')}>
          <thead><tr><th scope="col">{t('path')}</th><th scope="col" class="num">{t('count')}</th><th scope="col" class="num">{t('failed')}</th></tr></thead>
          <tbody>
            {#each top_paths.slice(0, 5) as row (row.path)}
              <tr><td class="font-mono text-xs break-all">{row.path}</td><td class="num">{number(row.requests)}</td><td class="num">{number(row.errors)}</td></tr>
            {/each}
          </tbody>
        </table>
      {/if}
    {/snippet}
  </Load>
</Section>
