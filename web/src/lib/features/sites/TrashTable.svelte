<script lang="ts">
  import type { Schemas } from '#lib/api/types.ts';
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Table, { type Column } from '#lib/ui/Table.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { purge, restore } from './actions.ts';

  const t = messages('sites.trashTable', {
    label: 'Sites in the trash', domain: 'Domain', moved: 'Moved to the trash', left: 'Deleted for good', disk: 'Disk', actions: 'Actions', restore: 'Restore', restoreOf: 'Restore {domain}', purge: 'Delete for good', purgeOf: 'Delete for good: {domain}',
    soon: 'within a day', days: 'in one day|in {count} days', none: 'The trash is empty', noneText: 'Sites you move to the trash stay here for 7 days and can be restored. Then their files and databases are deleted for good.', note: 'After 7 days a site’s files and databases are deleted for good.', sites: 'All sites',
  });
  type Site = Schemas['SiteSummary'];
  let { sites }: { sites: Site[] } = $props();
  const KEPT = 7 * 86_400;
  const left = (site: Site) => Math.ceil((site.trashed_at + KEPT - Date.now() / 1000) / 86_400);
  const columns = $derived<Column<Site>[]>([
    { key: 'domain', label: t('domain'), value: (site) => site.domain, cell: domain },
    { key: 'moved', label: t('moved'), value: (site) => site.trashed_at, cell: moved, from: 'md' },
    { key: 'left', label: t('left'), value: (site) => site.trashed_at, cell: remaining, from: 'sm' },
    { key: 'disk', label: t('disk'), value: (site) => site.disk_bytes, cell: disk, num: true, from: 'lg' },
    ...(allowed('restoreSite') ? ([{ key: 'actions', label: t('actions'), quiet: true, cell: actions, num: true }] satisfies Column<Site>[]) : []),
  ]);
</script>

{#snippet domain(site: Site)}<span class="block font-medium break-all">{site.domain}</span><span class="block font-mono text-xs text-muted">{site.name}</span>{/snippet}
{#snippet moved(site: Site)}<Time at={site.trashed_at} />{/snippet}
{#snippet remaining(site: Site)}{left(site) <= 1 ? t('soon') : t('days', { count: left(site) })}{/snippet}
{#snippet disk(site: Site)}{bytes(site.disk_bytes)}{/snippet}
{#snippet actions(site: Site)}
  <span class="flex flex-wrap justify-end gap-1">
    <button type="button" class="btn btn-sm" aria-label={t('restoreOf', { domain: site.domain })} onclick={() => restore(site.id)}><Icon name="rotate-ccw" />{t('restore')}</button>
    <button type="button" class="btn btn-sm btn-danger" aria-label={t('purgeOf', { domain: site.domain })} onclick={() => purge(site)}><Icon name="trash" /><span class="max-sm:sr-only">{t('purge')}</span></button>
  </span>
{/snippet}

{#if sites.length}<p class="mb-2 text-[13px] text-muted">{t('note')}</p>{/if}
<Table label={t('label')} rows={sites} {columns} key={(site) => site.id}>
  {#snippet empty()}<EmptyState icon="trash" title={t('none')} text={t('noneText')}><a class="btn" href="/sites">{t('sites')}</a></EmptyState>{/snippet}
</Table>
