<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { goto } from '$app/navigation';
  import { page } from '$app/state';
  import { planState, plansOptions } from '#lib/features/backups/backup.ts';
  import BackupTable from '#lib/features/backups/BackupTable.svelte';
  import SiteBackups from '#lib/features/backups/SiteBackups.svelte';
  import CreateSite from '#lib/features/sites/CreateSite.svelte';
  import { sitesOptions } from '#lib/features/sites/queries.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Select from '#lib/ui/Select.svelte';

  const t = messages('backups.sites', {
    site: 'Site', all: 'All sites', none: 'No sites yet', noneText: 'Backups are made per site, with its files and databases.',
    none_plan: '{site} (no backups)', off: '{site} (schedule off)', never: '{site} (no good backup yet)', failed: '{site} (last run failed)', second: '{site} (second backup failed)',
  });
  const query = createQuery(() => sitesOptions());
  const plans = createQuery(() => ({ ...plansOptions(), enabled: allowed('listBackupPlans') }));
  /** The site's name, with what is missing for its backups. */
  function label({ id, domain }: { id: number; domain: string }): string {
    const state = plans.data ? planState(plans.data, id) : 'good';
    return state === 'good' ? domain : t(state === 'none' ? 'none_plan' : state, { site: domain });
  }
  const wanted = $derived(Number(page.url.searchParams.get('site')));
  /** Who may not list the schedules has no table to choose from, and starts with the first site. */
  const current = $derived(query.data?.find((site) => site.id === wanted) ?? (allowed('listBackupPlans') ? undefined : query.data?.[0]));
  /** Set back when somebody stays because of unsaved changes. */
  function change(event: Event & { currentTarget: HTMLSelectElement }) {
    const { currentTarget: select } = event;
    void goto(`/backups?site=${select.value}`, { replace: true, reset: false }).finally(() => (select.value = String(current?.id)));
  }
</script>

<Load {query}>
  {#snippet children(sites)}
    {#if current}
      <div class="flex flex-wrap items-end gap-3">
        <Select class="w-full max-w-sm" label={t('site')} value={current.id} onchange={change} options={sites.map((site) => ({ value: site.id, label: label(site) }))} />
        {#if allowed('listBackupPlans')}<a class="btn" href="/backups"><Icon name="arrow-left" />{t('all')}</a>{/if}
      </div>
      {#key current.id}<SiteBackups siteId={current.id} site={current.domain} />{/key}
    {:else if sites.length}
      <BackupTable {sites} />
    {:else}
      <div class="card">
        <EmptyState icon="archive" title={t('none')} text={t('noneText')}><CreateSite /></EmptyState>
      </div>
    {/if}
  {/snippet}
</Load>
