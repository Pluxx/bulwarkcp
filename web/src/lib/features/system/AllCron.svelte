<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import CronResult from '#lib/features/sites/CronResult.svelte';
  import { joinCommand } from '#lib/features/sites/draft.ts';
  import OnceState from '#lib/features/sites/OnceState.svelte';
  import { describeRuns, isSpent, unixTime } from '#lib/features/sites/schedule.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';

  type Entry = Schemas['SiteCron'];
  const t = messages('system.cron', {
    note: 'Scheduled commands of all sites. Choose a site to add, change or run one.', label: 'Scheduled commands of all sites', filter: 'Filter commands', site: 'Site', name: 'Command', schedule: 'When', last: 'Last run', next: 'Next run', off: 'Switched off',
    none: 'No scheduled commands yet', noneText: 'Add one in a site, under Cron.', sites: 'Show sites',
  });
  const query = createQuery(() => ({ queryKey: keys.sites.cron, queryFn: () => ok(api.GET('/cron')) }));
  const nextRun = ({ job }: Entry) => (job.enabled ? unixTime(job.next_run) : 0);
  const columns: Column<Entry>[] = [
    { key: 'site', label: t('site'), value: (entry) => entry.site, cell: site, from: 'sm' },
    { key: 'name', label: t('name'), value: ({ job }) => `${job.name} ${joinCommand(job.command)}`, cell: name },
    { key: 'schedule', label: t('schedule'), value: ({ job }) => describeRuns(job), from: 'lg' },
    { key: 'last', label: t('last'), value: ({ job }) => unixTime(job.last_run), cell: last },
    { key: 'next', label: t('next'), value: nextRun, cell: next, from: 'md' },
  ];
</script>

{#snippet site(entry: Entry)}<a class="link font-medium" href="/sites/{entry.site_id}/cron">{entry.site}</a>{/snippet}
{#snippet name({ job, site_id, site }: Entry)}
  <a class="link text-xs sm:hidden" href="/sites/{site_id}/cron">{site}</a>
  <span class="block font-medium">{job.name}</span>
  <span class="block font-mono text-xs wrap-anywhere text-muted">{joinCommand(job.command)}</span>
  <span class="block text-xs text-muted lg:hidden">{describeRuns(job)}</span>
  {#if isSpent(job)}<span class="mt-0.5 block md:hidden"><OnceState cron={job} /></span>{/if}
{/snippet}
{#snippet last({ job }: Entry)}<CronResult cron={job} />{/snippet}
{#snippet next(entry: Entry)}{#if isSpent(entry.job)}<OnceState cron={entry.job} />{:else if !entry.job.enabled}<span class="text-subtle">{t('off')}</span>{:else if nextRun(entry)}<Time at={nextRun(entry)} />{:else}–{/if}{/snippet}

<p class="text-[13px] text-muted">{t('note')}</p>
<Load {query}>
  {#snippet children(rows)}
    <Table label={t('label')} {rows} {columns} key={(entry) => entry.job.id} filter={rows.length ? t('filter') : undefined} sort={{ key: 'site', down: false }}>
      {#snippet empty()}<EmptyState icon="calendar-time" title={t('none')} text={t('noneText')}><a class="btn" href="/sites">{t('sites')}</a></EmptyState>{/snippet}
    </Table>
  {/snippet}
</Load>
