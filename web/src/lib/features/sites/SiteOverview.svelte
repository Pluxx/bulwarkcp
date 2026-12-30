<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { bytes, date } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { isOver, isPlanned, jobsPanel } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Section from '#lib/ui/Section.svelte';
  import State from '#lib/ui/State.svelte';
  import { offLabel, switchOffHttps } from '#lib/features/certificates/https.ts';
  import { databasesOptions } from '#lib/features/databases/queries.ts';
  import JobState from '#lib/features/jobs/JobState.svelte';
  import { jobsOptions } from '#lib/features/jobs/queries.ts';
  import NotesSection from '#lib/features/notes/NotesSection.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { kindOf, uptimeOptions } from '#lib/features/monitoring/uptime.ts';
  import { failedDeploy } from './builds.ts';
  import { joinCommand } from './draft.ts';
  import { APPS, isApp } from './apps.ts';
  import { hasProcess, openSite, siteUrl, tlsState } from './site.ts';
  import PutCode from './PutCode.svelte';
  import AppTile from '../apps/AppTile.svelte';
  import SiteMetrics from './SiteMetrics.svelte';
  import SiteNotice from './SiteNotice.svelte';
  import SiteStart from './SiteStart.svelte';
  import SiteTraffic from './SiteTraffic.svelte';
  import Tile from './Tile.svelte';
  import WordPressUpdates from './WordPressUpdates.svelte';

  const t = messages('sites.overview', {
    process: 'Processes', idle: 'Ready, starts with the next request', running: '{memory} of {limit} memory', unlimited: '{memory} memory', stopped: 'Not running', noProcess: 'Not needed', noProcessText: 'The web server answers by itself', unknown: 'Unknown',
    disk: 'Disk space', noDisk: 'Not measured yet', noDiskText: 'Measured once a day and after larger changes', folder: 'Folder',
    uptime: 'Uptime', unwatched: 'Not checked', watch: 'Add a check', checks: 'Uptime checks', answered: 'Answered in {ms} ms', waiting: 'Not checked yet', checkOff: 'The check is switched off',
    deployFailed: 'The last deploy failed: {error}', showLog: 'Show log',
    deploy: 'Last deploy', noDeploy: 'Not set up', setUp: 'Set up Git deploy', noDeployYet: 'Not deployed yet',
    certificate: 'Certificate', none: 'None', until: 'Valid until {date}', noCertText: 'Visitors see a warning or use plain HTTP', get: 'Get a certificate', manage: 'Certificates',
    backup: 'Last backup', noBackup: 'No backups', planBackup: 'Plan backups', backupFailed: 'The last attempt failed', backupRunning: 'A backup is running', backupOk: 'The last backup worked', secondFailed: 'The second backup failed', backupOff: 'The schedule is switched off', noBackupYet: 'Not run yet', backups: 'Backups',
    about: 'About this site', kind: 'Kind', php: 'PHP {version}', franken: 'PHP {version} with FrankenPHP', static: 'Static files', app: 'App', proxy: 'Proxy', container: 'Container app', domains: 'Domains', redirects: 'Redirected here', command: 'Start command', port: 'Port', created: 'Created', docroot: 'Public folder', installed: 'Installed app', signIn: 'Sign in', newTab: '(opens in a new tab)', name: 'Site name', database: 'Database', databases: 'Databases',
    jobs: 'Recent jobs', allJobs: 'All jobs', noJobs: 'No jobs yet', noJobsText: 'Deploys, backups and changes of this site show up here.',
  });
  const open = openSite();
  const site = $derived(open());
  const params = $derived({ params: { path: { site_id: site.id } } });
  const units = createQuery(() => ({ queryKey: keys.sites.sub(site.id, 'units'), queryFn: () => ok(api.GET('/sites/{site_id}/units', params)), enabled: hasProcess(site.config.kind) && site.state !== 'pending' }));
  const git = createQuery(() => ({ queryKey: keys.sites.sub(site.id, 'git'), queryFn: () => ok(api.GET('/sites/{site_id}/git', params)), enabled: allowed('getGitDeploy') && site.config.kind !== 'proxy' && site.state !== 'pending' }));
  const backup = createQuery(() => ({ queryKey: keys.sites.sub(site.id, 'backup-status'), queryFn: () => ok(api.GET('/sites/{site_id}/backup-status', params)), enabled: allowed('getBackupStatus') && !site.container_app }));
  const jobs = createQuery(() => jobsOptions(site.id));

  const checks = createQuery(() => ({ ...uptimeOptions(), enabled: allowed('listUptime') }));
  const ORDER = ['down', 'unknown', 'up'];
  /** The worst of the site's checks; one that is off counts last. */
  const check = $derived((checks.data ?? []).filter((one) => one.site_id === site.id && kindOf(one) === 'http').sort((a, b) => Number(b.enabled) - Number(a.enabled) || ORDER.indexOf(a.state) - ORDER.indexOf(b.state))[0]);
  const failed = $derived(failedDeploy(jobs.data));

  const running = $derived(jobs.data?.findLast((job) => !isOver(job.state) && !isPlanned(job)));

  const main = $derived(units.data?.find(({ name }) => name.replace(/(?:-frankenphp)?(?:\.service)?$/, '') === `bulwarkcp-site-${site.name}`));
  const memory = $derived(units.data?.find(({ name }) => name.endsWith('.slice'))?.memory || (units.data ?? []).reduce((sum, unit) => sum + unit.memory, 0));
  /** 0 until the server has filled in its default. */
  const limit = $derived(site.config.limits.memory_mb * 1024 ** 2);
  const databases = createQuery(() => ({ ...databasesOptions(site.id), enabled: allowed('listDatabases') }));
  const tls = $derived(tlsState(site));
  const app = $derived(isApp(site.app) ? APPS[site.app] : undefined);
  const facts = $derived<[string, string][]>([
    [t('kind'), site.config.kind === 'php' ? t(site.config.php.runtime === 'frankenphp' ? 'franken' : 'php', { version: site.config.php_version }) : t(site.container_app ? 'container' : site.config.kind)],
    [t('domains'), site.config.domains.join(', ')],
    ...(site.config.redirect_domains.length ? [[t('redirects'), site.config.redirect_domains.join(', ')] as [string, string]] : []),
    ...(site.config.kind === 'php' || site.config.kind === 'static' ? [[t('docroot'), site.config.docroot] as [string, string]] : []),
    ...(site.config.kind === 'app' ? [[t('command'), joinCommand(site.config.command)] as [string, string]] : []),
    ...(site.config.kind === 'app' || (site.config.kind === 'proxy' && !site.container_app) ? [[t('port'), String(site.config.port)] as [string, string]] : []),
    [t('name'), site.name],
    ...(site.container_app ? [] : [[t('folder'), `/srv/sites/${site.name}/app`] as [string, string]]),
    [t('created'), date(site.created_at)],
  ]);
</script>

<SiteNotice {site} job={running} last={jobs.data?.[0]} />
<SiteStart {site} />
{#if git.data && !git.data.repository && site.state === 'active' && !running && allowed('listFiles')}<PutCode {site} />{/if}

<ul class="grid grid-cols-2 gap-2 wrap-break-word hyphens-auto sm:grid-cols-3 sm:gap-3 lg:grid-cols-[repeat(auto-fit,minmax(9.5rem,1fr))]">
  {#if site.container_app}{#if allowed('getApp')}<AppTile siteId={site.id} />{/if}{:else}
  <Tile icon="activity" label={t('process')} loading={units.isLoading} failed={units.isError}>
    {#if !hasProcess(site.config.kind)}{t('noProcess')}
    {:else if main}<State state={main.active === 'active' ? 'running' : main.active} good />{:else}{t('unknown')}{/if}
    {#snippet note()}{!hasProcess(site.config.kind) ? t('noProcessText') : main?.sub === 'idle' ? t('idle') : main?.active === 'active' ? (limit ? t('running', { memory: bytes(memory), limit: bytes(limit) }) : t('unlimited', { memory: bytes(memory) })) : main ? t('stopped') : ''}{/snippet}
  </Tile>
  <Tile icon="hard-drive" label={t('disk')}>
    {site.disk_bytes ? bytes(site.disk_bytes) : t('noDisk')}
    {#snippet note()}{site.disk_bytes ? '' : t('noDiskText')}{/snippet}
  </Tile>
  {/if}
  {#if allowed('getGitDeploy') && site.config.kind !== 'proxy'}
    <Tile icon="git-branch" label={t('deploy')} loading={git.isLoading} failed={git.isError} bad={Boolean(failed)}>
      {#if git.data?.last_deploy_at}<Time at={git.data.last_deploy_at} />{:else}{git.data?.repository ? t('noDeployYet') : t('noDeploy')}{/if}
      {#snippet note()}{#if failed}<span class="line-clamp-3 break-words">{t('deployFailed', { error: failed.error })}</span> <button type="button" class="link" onclick={() => jobsPanel.show(failed.id)}>{t('showLog')}</button>{:else if git.data?.last_deploy_at}<span class="block truncate font-mono" data-tip={git.data.last_commit}>{git.data.last_commit}</span>{:else}<a class="link" href="/sites/{site.id}/deploy">{t('setUp')}</a>{/if}{/snippet}
    </Tile>
  {/if}
  <Tile icon="certificate" label={t('certificate')}>
    {#if tls === 'none'}{t('none')}{:else}<State state={tls} />{/if}
    {#snippet note()}{#if tls === 'none'}{t('noCertText')}. {#if allowed('requestCertificate')}<a class="link" href="/certificates?request={site.id}">{t('get')}</a>{/if}{:else}{site.certificate?.last_error || (site.certificate?.not_after ? t('until', { date: date(site.certificate.not_after) }) : '')} <a class="link" href="/certificates?site={site.id}">{t('manage')}</a>{#if site.certificate && site.certificate.state !== 'pending' && site.state !== 'trashed' && allowed('removeSiteCertificate')}<br /><button type="button" class="link mt-1 min-h-7 text-start" onclick={() => void switchOffHttps(site, site.certificate!)}>{offLabel(site.certificate)}</button>{/if}{/if}{/snippet}
  </Tile>
  {#if allowed('getBackupStatus') && !site.container_app}
    {const state = $derived(backup.data?.state ?? 'none')}
    <Tile icon="archive" label={t('backup')} loading={backup.isLoading} failed={backup.isError} bad={state === 'failed' || state === 'none' || backup.data?.second?.state === 'failed'}>
      {#if backup.data?.last_ok_at}<Time at={backup.data.last_ok_at} />{:else}{state === 'none' ? t('noBackup') : t('noBackupYet')}{/if}
      {#snippet note()}
        {state === 'failed' ? `${t('backupFailed')}. ` : state === 'running' ? `${t('backupRunning')}. ` : state === 'off' ? `${t('backupOff')}. ` : state === 'ok' ? `${t('backupOk')}. ` : ''}{backup.data?.second?.state === 'failed' ? `${t('secondFailed')}. ` : ''}
        {#if allowed('getBackupPlan')}<a class="link" href="/backups?site={site.id}">{state === 'none' && allowed('setBackupPlan') ? t('planBackup') : t('backups')}</a>{/if}
      {/snippet}
    </Tile>
  {/if}
  {#if allowed('listUptime')}
    <Tile icon="heartbeat" label={t('uptime')} loading={checks.isLoading} failed={checks.isError} bad={check?.enabled && check.state === 'down'}>
      {#if !check}{t('unwatched')}{:else}<State state={check.enabled ? check.state : 'disabled'} label={check.enabled && check.state === 'unknown' ? t('waiting') : undefined} />{/if}
      {#snippet note()}
        {#if !check}{#if allowed('createUptime')}<a class="link" href="/monitoring/uptime?site={site.id}">{t('watch')}</a>{/if}
        {:else}{!check.enabled ? `${t('checkOff')}. ` : check.state === 'down' ? `${check.last_error} ` : check.state === 'up' && check.last_ms ? `${t('answered', { ms: check.last_ms })}. ` : ''}<a class="link" href="/monitoring/uptime">{t('checks')}</a>{/if}
      {/snippet}
    </Tile>
  {/if}
</ul>

{#if hasProcess(site.config.kind) && allowed('getMetrics')}<SiteMetrics name={site.name} />{/if}

<div class="grid items-start gap-4 lg:grid-cols-2">
  {#if allowed('getSiteTraffic')}<SiteTraffic id={site.id} />{/if}
  <div class="grid min-w-0 gap-4">
    {#if site.app === 'wordpress' && site.state !== 'pending'}<WordPressUpdates siteId={site.id} />{/if}
    <Section title={t('jobs')}>
      {#snippet actions()}<a class="link text-[13px]" href="/jobs">{t('allJobs')}</a>{/snippet}
      <Load query={jobs}>
        {#snippet children(list)}
          {#if list.length === 0}<EmptyState icon="jobs" title={t('noJobs')} text={t('noJobsText')} />{/if}
          <ul class="divide-y divide-border">
            {#each list.slice(0, 6) as job (job.id)}
              <li>
                <button type="button" class="flex w-full items-center gap-3 px-4 py-2 text-start hover:bg-surface-3 focus-visible:-outline-offset-2" onclick={() => jobsPanel.show(job.id)}>
                  <span class="min-w-0 flex-1"><span class="block truncate text-[13px] font-medium">{job.title}</span><span class="block text-xs text-muted"><Time at={job.created_at} /> · {job.actor}</span></span>
                  <JobState {job} />
                </button>
              </li>
            {/each}
          </ul>
        {/snippet}
      </Load>
    </Section>
    {#if allowed('getSiteNotes')}<NotesSection kind="site" id={site.id} editable={allowed('setSiteNotes') && site.state !== 'trashed'} />{/if}
    <Section title={t('about')}>
      <dl class="grid grid-cols-[auto_1fr] px-4 py-1 text-[13px]">
        {#each facts as [label, value], i (label)}
          <dt class="py-1.5 pe-6 text-muted {i ? 'border-t border-border' : ''}">{label}</dt>
          <dd class="min-w-0 py-1.5 font-medium break-words {i ? 'border-t border-border' : ''}">{value}</dd>
        {/each}
        {#if app}
          <dt class="border-t border-border py-1.5 pe-6 text-muted">{t('installed')}</dt>
          <dd class="min-w-0 border-t border-border py-1.5 font-medium break-words">{app.name}{#if app.login && siteUrl(site)}{' · '}<a class="link" href="{siteUrl(site)}{app.login}" target="_blank" rel="noreferrer">{t('signIn')} <span class="sr-only">{t('newTab')}</span></a>{/if}</dd>
        {/if}
        {#if databases.data?.length}
          <dt class="border-t border-border py-1.5 pe-6 text-muted">{databases.data.length > 1 ? t('databases') : t('database')}</dt>
          <dd class="min-w-0 border-t border-border py-1.5 font-medium break-words">{#each databases.data as { id, engine, name }, at (id)}{at ? ', ' : ''}<a class="link" href="/databases?tab={engine}">{name}</a>{/each}</dd>
        {/if}
      </dl>
    </Section>
  </div>
</div>
