<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { jobsPanel } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed, feature } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import type { IconName } from '#lib/ui/icons.ts';
  import Load from '#lib/ui/Load.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import JobState from '#lib/features/jobs/JobState.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { fold } from '#lib/ui/motion.ts';
  import AlertAction from '#lib/features/monitoring/AlertAction.svelte';
  import AlertItem from '#lib/features/monitoring/AlertItem.svelte';
  import DiskForecast from '#lib/features/monitoring/DiskForecast.svelte';
  import MuteNotice from '#lib/features/monitoring/MuteNotice.svelte';
  import { channelsOptions } from '#lib/features/monitoring/channels.ts';
  import CreateSite from '#lib/features/sites/CreateSite.svelte';
  import { sitesOptions } from '#lib/features/sites/queries.ts';
  import { mayOpen } from '#lib/shell/nav.ts';
  import RebuildNotice from '#lib/features/panel-backup/RebuildNotice.svelte';
  import ArrangeDialog from './ArrangeDialog.svelte';
  import { arrangement, isHalf, type Block } from './arrangement.svelte.ts';
  import CustomerUsage from './CustomerUsage.svelte';
  import { refresh } from './refresh.svelte.ts';
  import RefreshMenu from './RefreshMenu.svelte';
  import FirstSteps from './FirstSteps.svelte';
  import SecondFactorHint from './SecondFactorHint.svelte';
  import ServerCharts from './ServerCharts.svelte';
  import ServerHardware from './ServerHardware.svelte';
  import SoftwareVersions from './SoftwareVersions.svelte';

  const t = messages('overview', {
    title: 'Overview', server: 'Server', running: '{count} running', troubled: '{count} with trouble', sites: 'Sites', sitesFailed: 'one failed|{count} failed', allFine: 'All running', noSites: 'None yet', noAccess: 'You have no access to a site yet', noAccessText: 'An admin can grant it.', stacks: 'Stacks', databases: 'Databases', renewed: 'All renewed in time',
    updates: 'Updates', security: 'one for security|{count} for security', noSecurity: 'None for security', reboot: 'Restart needed', alerts: 'Open alerts', noAlerts: 'No open alerts', panelOnly: 'Without a notification channel you only see alerts here.', channels: 'Add a notification channel', allAlerts: 'All alerts',
    lastVisit: 'Your last visit:', noneFailed: 'No failed sign-ins since then', signInsFailed: '1 failed sign-in since then|{count} failed sign-ins since then',
    jobs: 'Recent jobs', noJobs: 'No jobs yet', allJobs: 'All jobs', expiringLabel: 'Expiring certificates', monitoring: 'All metrics', lastMinutes: 'Last 5 minutes', lastHour: 'Last hour', arrange: 'Arrange the overview', hidden: 'All blocks are hidden.',
  });
  let arranging = $state(false);
  const among: Block[] = ['numbers', ...(allowed('getHardware') ? ['hardware' as const] : []), ...(allowed('getMetrics') ? ['server' as const] : []), 'jobs', ...(allowed('getSoftware') ? ['software' as const] : [])];
  type Tile = { label: string; icon: IconName; value: number; note?: string; bad?: boolean; href: string };
  const query = createQuery(() => ({ queryKey: keys.dashboard, queryFn: () => ok(api.GET('/dashboard')) }));
  const channels = createQuery(() => ({ ...channelsOptions(), enabled: allowed('listChannels') }));
  /** Undefined while unknown, also for those who may not see the channels. */
  const notifies = $derived(channels.data?.some((channel) => channel.enabled));
  /** The dashboard only counts failed sites; a single one can be opened directly. */
  const sites = createQuery(() => ({ ...sitesOptions(), enabled: query.data?.sites_failed === 1 }));
  const failed = $derived(sites.data?.find(({ state }) => state === 'failed'));

  const tiles = (d: Schemas['Dashboard']): Tile[] => [
    { label: t('sites'), icon: 'globe', value: d.sites, note: d.sites_failed ? t('sitesFailed', { count: d.sites_failed }) : d.sites ? t('allFine') : t('noSites'), bad: d.sites_failed > 0, href: d.sites_failed === 1 && failed ? `/sites/${failed.id}` : '/sites' },
    ...(allowed('listStacks') ? [{ label: t('stacks'), icon: 'docker' as const, value: d.stacks, note: d.stacks_troubled ? t('troubled', { count: d.stacks_troubled }) : d.stacks ? t('running', { count: d.stacks_running ?? 0 }) : undefined, bad: (d.stacks_troubled ?? 0) > 0, href: '/docker' }] : []),
    ...(feature('databases') ? [{ label: t('databases'), icon: 'database' as const, value: d.databases, href: '/databases' }] : []),
    { label: t('expiringLabel'), icon: 'certificate', value: d.certificates_expiring, note: d.certificates_expiring ? undefined : t('renewed'), bad: d.certificates_expiring > 0, href: '/certificates' },
    ...(allowed('listPackages') ? [{ label: t('updates'), icon: 'refresh' as const, value: d.updates, note: d.reboot_required ? t('reboot') : d.security_updates ? t('security', { count: d.security_updates }) : t('noSecurity'), bad: d.reboot_required || d.security_updates > 0, href: d.reboot_required ? '/system' : '/system/updates' }] : []),
  ];
</script>

<PageHeader title={t('title')}>
  {#snippet actions()}{#if allowed('getMetrics')}<RefreshMenu />{/if}<button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('arrange')} onclick={() => (arranging = true)}><Icon name="layout-dashboard" /></button><CreateSite class="btn-sm" />{/snippet}
</PageHeader>
<Page>
  <RebuildNotice />
  <SecondFactorHint />
  <MuteNotice />
  <Load {query}>
    {#snippet loading()}<Skeleton class="h-20" /><Skeleton class="h-48" /><Skeleton class="h-48" />{/snippet}
    {#snippet children(dashboard)}
      {#if dashboard.last_visit}
        {const failed = $derived(dashboard.last_visit.failed_sign_ins)}
        <p class="flex flex-wrap items-center gap-x-1.5 text-[13px] text-muted">
          <span>{t('lastVisit')} <Time at={dashboard.last_visit.at} /></span><span aria-hidden="true">·</span>
          {#if failed}<a class="link" href="/audit?q=login">{t('signInsFailed', { count: failed })}</a>{:else}<span>{t('noneFailed')}</span>{/if}
        </p>
      {/if}
      {const empty = $derived(dashboard.sites + dashboard.stacks === 0)}
      {#if empty && allowed('createSite')}<FirstSteps {notifies} />
      {:else if empty}<div class="card"><EmptyState icon="globe" title={t('noAccess')} text={t('noAccessText')} /></div>
      {/if}
      <div>
      {#if dashboard.alerts.length}
        <div transition:fold><Section title={t('alerts')}>
          {#snippet actions()}{#if mayOpen('/monitoring/alerts')}<a class="link text-[13px]" href="/monitoring/alerts">{t('allAlerts')}</a>{/if}{/snippet}
          <ul class="px-1 pb-2">{#each dashboard.alerts.slice(0, 6) as alert (alert.id)}<AlertItem {alert}><AlertAction {alert} /></AlertItem>{/each}</ul>
        </Section></div>
      {:else}
        <p in:fold class="flex flex-wrap items-center gap-x-2 gap-y-1 text-[13px] text-muted">
          <Icon name="circle-check" class="text-success" />{t('noAlerts')}
          {#if notifies === false && !empty}<span>· {t('panelOnly')} <a class="link" href="/monitoring/channels">{t('channels')}</a></span>{/if}
        </p>
      {/if}
      </div>
      {#if dashboard.customer}<CustomerUsage account={dashboard.customer} />{/if}
      {#snippet numbers()}
        <ul class="stagger flex flex-wrap gap-2 sm:gap-3.5">
          {#each tiles(dashboard) as tile (tile.label)}
            <li class="min-w-0 flex-1 basis-[calc(50%-.5rem)] sm:basis-[calc(33.3%-.75rem)] lg:basis-40">
              <a href={tile.href} class="card block h-full px-4 py-3.5 max-sm:px-3 max-sm:py-2.5">
                <span class="flex items-center gap-2.5 text-[13px] text-muted"><span class="chip"><Icon name={tile.icon} /></span><span class="truncate">{tile.label}</span></span>
                <span class="block mt-1.5 text-[30px] leading-9 max-sm:mt-1 max-sm:text-[24px] max-sm:leading-7 font-semibold tabular-nums tracking-[-0.03em]">{tile.value}</span>
                {#if tile.note}<span class="flex items-center gap-1 text-xs {tile.bad ? 'text-warning' : 'text-subtle'}">{#if tile.bad}<Icon name="triangle-alert" class="size-3" />{/if}{tile.note}</span>{/if}
              </a>
            </li>
          {/each}
        </ul>
      {/snippet}
      {#snippet hardware()}<ServerHardware />{/snippet}
      {#snippet server()}<section aria-labelledby="overview-server">
        <div class="mb-2 flex items-baseline justify-between"><h2 id="overview-server" class="text-[15px] font-semibold">{t('server')} <span class="ms-1 text-xs font-normal text-muted">{refresh.every ? t('lastMinutes') : t('lastHour')}</span></h2><a class="link text-[13px]" href="/monitoring">{t('monitoring')}</a></div>
        <div class="mb-2 grid gap-2 empty:hidden"><DiskForecast /></div>
        <ServerCharts />
      </section>{/snippet}
      {#snippet jobs()}
        <Section title={t('jobs')}>
          {#snippet actions()}<a class="link text-[13px]" href="/jobs">{t('allJobs')}</a>{/snippet}
          {#if dashboard.jobs.length === 0}<EmptyState icon="layers" title={t('noJobs')} />{/if}
          <ul class="pb-2">
            {#each dashboard.jobs.slice(0, 8) as job (job.id)}
              <li transition:fold>
                <button type="button" class="flex w-full items-center gap-3 px-4 py-2 text-start transition-colors duration-300 hover:bg-surface-2 focus-visible:-outline-offset-2" onclick={() => jobsPanel.show(job.id)}>
                  <span class="min-w-0 flex-1"><span class="block truncate text-[13px] font-medium">{job.title}</span><span class="block text-xs text-muted"><Time at={job.created_at} /> · {job.actor}</span></span>
                  <JobState {job} />
                </button>
              </li>
            {/each}
          </ul>
        </Section>
      {/snippet}
      {#snippet software()}<SoftwareVersions />{/snippet}
      {const content = { numbers, hardware, server, jobs, software }}
      {const shown = $derived(arrangement.blocks.filter((one) => one.shown && among.includes(one.block) && (one.block !== 'numbers' || !empty)).map(({ block }) => block))}
      <div class="grid gap-4 empty:hidden lg:grid-cols-2">
        {#each shown as block, at (block)}<div class="min-w-0 {isHalf(shown, at) ? '' : 'lg:col-span-2'}">{@render content[block]()}</div>{/each}
      </div>
      {#if !shown.length}<p class="text-[13px] text-muted">{t('hidden')}</p>{/if}
    {/snippet}
  </Load>
</Page>
{#if arranging}<ArrangeDialog {among} onclose={() => (arranging = false)} />{/if}
