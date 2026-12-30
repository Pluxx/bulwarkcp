<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import type { Snippet } from 'svelte';
  import { page } from '$app/state';
  import { api, ApiError, ok } from '#lib/api/client.ts';
  import type { OperationId } from '#lib/api/types.ts';
  import { mayUseShell } from '#lib/features/customer/limits.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import MuteButton from '#lib/features/monitoring/MuteButton.svelte';
  import MuteNotice from '#lib/features/monitoring/MuteNotice.svelte';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import type { IconName } from '#lib/ui/icons.ts';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import State from '#lib/ui/State.svelte';
  import Tabs from '#lib/ui/Tabs.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { refreshAfterJobs } from './actions.ts';
  import { mainDomain, setOpenSite, tlsState, type Site } from './site.ts';
  import SiteActions from './SiteActions.svelte';

  const t = messages('sites.one', {
    sites: 'Sites', site: 'Site', tabs: 'Parts of the site', overview: 'Overview', app: 'App', files: 'Files', settings: 'Settings', env: 'Variables', deploy: 'Git deploy', packages: 'Packages', plugins: 'Plugins', cron: 'Cron', sftp: 'SFTP keys', ssh: 'SFTP & SSH', logs: 'Logs', traffic: 'Traffic', terminal: 'Terminal', copies: 'Copies',
    noTls: 'No certificate', tls: 'Certificate: {state}', valid: 'valid', expiring: 'expires soon', expired: 'expired', failed: 'failed', pending: 'pending', staging: 'Staging copy', gone: 'This site does not exist', goneText: 'It was deleted, or you have no access to it.', all: 'All sites',
    trashed: 'This site is in the trash', trashedText: 'It is offline. After 7 days its files and databases are deleted for good. Restore it to use it again.', since: 'Moved to the trash', trash: 'Open trash',
  });
  let { id, children }: { id: number; children: Snippet } = $props();
  const query = createQuery(() => ({ queryKey: keys.sites.one(id), queryFn: () => ok(api.GET('/sites/{site_id}', { params: { path: { site_id: id } } })) }));
  const site = $derived(query.data);
  setOpenSite(() => query.data!);
  const missing = $derived(query.error instanceof ApiError && query.error.status === 404);

  const base = $derived(`/sites/${id}`);
  type Tab = { id: 'overview' | 'app' | 'files' | 'settings' | 'env' | 'deploy' | 'packages' | 'cron' | 'sftp' | 'logs' | 'traffic' | 'terminal' | 'copies'; icon: IconName; needs?: OperationId };
  const TABS: Tab[] = [
    { id: 'overview', icon: 'layout-dashboard' }, { id: 'app', icon: 'docker', needs: 'getApp' }, { id: 'files', icon: 'folder', needs: 'listFiles' }, { id: 'settings', icon: 'sliders', needs: 'updateSite' }, { id: 'env', icon: 'variable', needs: 'listEnv' },
    { id: 'deploy', icon: 'git-branch', needs: 'getGitDeploy' }, { id: 'packages', icon: 'package', needs: 'getComposer' }, { id: 'cron', icon: 'calendar-time', needs: 'listCron' }, { id: 'sftp', icon: 'key', needs: 'listSshKeys' }, { id: 'logs', icon: 'logs', needs: 'getSiteLogs' }, { id: 'traffic', icon: 'chart', needs: 'getSiteRequests' }, { id: 'terminal', icon: 'terminal', needs: 'openTerminal' }, { id: 'copies', icon: 'copy', needs: 'cloneSite' },
  ];
  const current = $derived(page.url.pathname.slice(base.length + 1).split('/')[0] || 'overview');
  /** What works on the files of a site; an app in a container has none there. */
  const NOT_FOR_APPS = ['files', 'env', 'deploy', 'cron', 'sftp', 'terminal', 'copies'];
  const tabItems = (open: Site) =>
    TABS.filter(({ id: tab, needs }) => (!needs || allowed(needs)) && !(open.container_app ? NOT_FOR_APPS.includes(tab) : tab === 'app') && !(tab === 'deploy' && open.config.kind === 'proxy') && !(tab === 'packages' && open.config.kind !== 'php')).map(({ id: tab, icon }) => ({ id: tab as string, icon, label: t(tab === 'sftp' && mayUseShell() ? 'ssh' : tab === 'packages' && open.app === 'wordpress' ? 'plugins' : tab), href: tab === 'overview' ? base : `${base}/${tab}` }));

  $effect(() => refreshAfterJobs(id));
</script>

{#if site}
  {const tls = $derived(tlsState(site))}
  <PageHeader title={mainDomain(site)} parents={[{ label: t('sites'), href: '/sites' }]}>
    {#snippet extra()}
      <State state={site.state} />
      {#if site.state !== 'trashed'}<State state={tls} label={tls === 'none' ? t('noTls') : t('tls', { state: t(tls) })} />{/if}
      {#if site.parent_id}<a class="badge" href="/sites/{site.parent_id}">{t('staging')}</a>{/if}
    {/snippet}
    {#snippet actions()}{#if site.state !== 'trashed'}<MuteButton siteId={id} />{/if}<SiteActions {site} />{/snippet}
    {#snippet tabs()}{#if site.state !== 'trashed'}<Tabs label={t('tabs')} {current} items={tabItems(site)} />{/if}{/snippet}
  </PageHeader>
  <Page>
    {#if site.state === 'trashed'}
      <div class="card">
        <EmptyState icon="trash" title={t('trashed')} text={t('trashedText')}>
          <p class="w-full text-xs text-subtle">{t('since')} <Time at={site.trashed_at} /></p>
          <a class="btn" href="/sites/trash">{t('trash')}</a>
        </EmptyState>
      </div>
    {:else}<MuteNotice siteId={id} />{@render children()}{/if}
  </Page>
{:else}
  <PageHeader title={t('site')} parents={[{ label: t('sites'), href: '/sites' }]} />
  <Page>
    {#if missing}<div class="card"><EmptyState icon="globe" title={t('gone')} text={t('goneText')}><a class="btn" href="/sites">{t('all')}</a></EmptyState></div>
    {:else if query.isError}<div class="card"><ErrorState error={query.error} retry={() => query.refetch()} /></div>
    {:else}<Skeleton class="h-24" /><Skeleton class="h-48" />{/if}
  </Page>
{/if}
