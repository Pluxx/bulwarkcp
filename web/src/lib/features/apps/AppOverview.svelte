<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import DeployKey from '#lib/features/sites/DeployKey.svelte';
  import { stackPlanOptions } from '#lib/features/docker/stack.ts';
  import { memoryText } from '#lib/features/docker/words.ts';
  import { jobsOptions } from '#lib/features/jobs/queries.ts';
  import Tile from '#lib/features/sites/Tile.svelte';
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { isOver, isPlanned, jobsPanel } from '#lib/jobs.svelte.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import CopyButton from '#lib/ui/CopyButton.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import State from '#lib/ui/State.svelte';
  import Time from '#lib/ui/Time.svelte';
  import UsageBar from '#lib/ui/UsageBar.svelte';
  import { control, stop, update } from './actions.ts';
  import { appGitOptions, shortDigest, stateOf, usesKey, type AppDetails } from './app.ts';
  import ReleaseList from './ReleaseList.svelte';
  import UpdateApp from './UpdateApp.svelte';

  const t = messages('apps.overview', {
    update: 'Update', first: 'Build and start', firstText: 'Once your Git host has the key, start the first build.', restart: 'Restart', stop: 'Stop', start: 'Start', running: 'In progress: {title}.', log: 'Show log', failed: 'The last change failed: {error}',
    seamless: 'An update gets the newest version of the source. Visitors notice nothing of it.', pausing: 'An update gets the newest version of the source. Visitors see a maintenance page meanwhile, because the app has a volume or a migration.', pinned: 'The image is fixed by its digest. To run another version, change it in the settings.',
    state: 'State', since: 'Since', version: 'Version', noVersion: 'None yet', release: 'Release {number}', copy: 'Copy the digest', health: 'Health check', healthy: 'Answers', unhealthy: 'Doesn’t answer', noHealth: 'Not running', memory: 'Memory', noMemory: 'Not known', of: '{used} of {limit}',
    backup: 'Last backup', noPlan: 'No backups', planned: 'Not run yet', plan: 'Plan backups', backups: 'Open backups', containers: 'Containers', noContainers: 'No containers. They appear when the app is started.',
  });
  let { details }: { details: AppDetails } = $props();
  const { app, config, containers, releases } = $derived(details);
  const live = $derived(releases.find(({ number }) => number === app.release));
  const digest = $derived(live && (live.digest || live.image_id));
  const jobs = createQuery(() => jobsOptions(app.site_id));
  const job = $derived(jobs.data?.findLast((one) => !isOver(one.state) && !isPlanned(one)));
  const busy = $derived(app.state === 'working' || Boolean(job));
  const plan = createQuery(() => ({ ...stackPlanOptions(app.stack_id), enabled: allowed('getStackBackupPlan') }));
  /** Until a first version runs, the repository may still be waiting for its deploy key. */
  const git = createQuery(() => ({ ...appGitOptions(app.site_id), enabled: app.source === 'git' && !app.release && allowed('updateApp') }));
  let asking = $state(false);
  const deployKey = $derived(!app.release && git.data && usesKey(git.data.repository) ? git.data.deploy_key : '');
  /** Missing for people who aren't admins. */
  const limit = $derived(config.limits?.memory_mb ?? 0);
  const pinned = $derived(config.source === 'image' && config.image.includes('@sha256:'));
</script>

<div class="empty:hidden" role="status">
  {#if job}<Notice>{t('running', { title: job.title })} <button type="button" class="link" onclick={() => jobsPanel.show(job.id)}>{t('log')}</button></Notice>{/if}
</div>
{#if app.last_error && !busy}<Notice type="error"><span class="break-words">{t('failed', { error: app.last_error })}</span></Notice>{/if}

{#if git.isError}<ErrorState error={git.error} retry={() => git.refetch()} />{/if}
{#if git.isLoading}<Skeleton class="h-40" />
{:else if deployKey}
  <DeployKey value={deployKey}>
    <div class="mt-2 flex flex-wrap items-center gap-x-4 gap-y-2 border-t border-border pt-4">
      <button type="button" class="btn btn-primary" disabled={busy} onclick={() => update(details)}><Icon name="play" />{t('first')}</button>
      <p class="min-w-0 flex-1 basis-60 text-[13px] text-muted">{t('firstText')}</p>
    </div>
  </DeployKey>
{:else if allowed('updateAppRelease')}
  <div class="flex flex-wrap items-center gap-x-4 gap-y-2">
    <div class="flex flex-wrap gap-2">
      <button type="button" class="btn btn-primary" disabled={busy} onclick={() => (app.source === 'git' && app.release ? (asking = true) : update(details))}><Icon name="updates" />{t('update')}</button>
      {#if app.state === 'stopped' || app.state === 'failed'}<button type="button" class="btn" disabled={busy || !app.release} onclick={() => control(app.site_id, 'start')}><Icon name="play" />{t('start')}</button>
      {:else}
        <button type="button" class="btn" disabled={busy || !app.release} onclick={() => control(app.site_id, 'restart')}><Icon name="restart" />{t('restart')}</button>
        <button type="button" class="btn" disabled={busy || !app.release} onclick={() => stop(app)}><Icon name="square" />{t('stop')}</button>
      {/if}
    </div>
    <p class="min-w-0 flex-1 basis-72 text-xs text-muted">{t(pinned ? 'pinned' : details.pauses ? 'pausing' : 'seamless')}</p>
  </div>
{/if}

<ul class="grid grid-cols-2 gap-2 wrap-break-word sm:grid-cols-3 sm:gap-3 lg:grid-cols-[repeat(auto-fit,minmax(11rem,1fr))]">
  <Tile icon="activity" label={t('state')}>
    <State {...stateOf(app.state)} />
    {#snippet note()}{#if live?.live_at}{t('since')} <Time at={live.live_at} />{/if}{/snippet}
  </Tile>
  <Tile icon={app.source === 'git' ? 'git-branch' : 'versions'} label={t('version')}>
    {#if app.version}<span class="font-mono text-sm break-all">{app.version}</span>{:else}{t('noVersion')}{/if}
    {#snippet note()}{#if live}{t('release', { number: live.number })}{/if}{#if digest}<span class="flex items-center gap-1"><span class="min-w-0 font-mono break-all" data-tip={digest}>{shortDigest(digest)}</span><CopyButton value={digest} label={t('copy')} /></span>{/if}{/snippet}
  </Tile>
  <Tile icon="heartbeat" label={t('health')} bad={details.healthy === false}>
    {#if details.healthy === undefined}{t('noHealth')}{:else}<State state={details.healthy ? 'healthy' : 'unhealthy'} label={t(details.healthy ? 'healthy' : 'unhealthy')} />{/if}
    {#snippet note()}{#if config.health_path}<span class="font-mono break-all">{config.health_path}</span>{/if}{/snippet}
  </Tile>
  <Tile icon="memory" label={t('memory')}>
    {#if !details.memory}{t('noMemory')}{:else if limit}<span class="text-sm">{t('of', { used: bytes(details.memory), limit: memoryText(limit) })}</span>{:else}{bytes(details.memory)}{/if}
    {#snippet note()}{#if details.memory && limit}<UsageBar label={t('memory')} used={details.memory} total={limit * 1024 ** 2} class="mt-0.5 w-32 max-w-full" />{/if}{/snippet}
  </Tile>
  {#if allowed('getStackBackupPlan')}
    <Tile icon="archive" label={t('backup')} loading={plan.isLoading} failed={plan.isError} bad={!plan.data}>
      {#if !plan.data}{t('noPlan')}{:else if plan.data.last_ok_at}<Time at={plan.data.last_ok_at} />{:else}{t('planned')}{/if}
      {#snippet note()}<a class="link" href="/docker/{app.stack_id}?tab=backups">{t(plan.data ? 'backups' : 'plan')}</a>{/snippet}
    </Tile>
  {/if}
</ul>

<div class="grid items-start gap-4 lg:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
  <ReleaseList {details} {busy} />
  <Section title={t('containers')}>
    {#if containers.length}
      <ul class="divide-y divide-border">
        {#each containers as container (container.id)}
          <li class="flex items-start gap-3 px-4 py-2.5 text-[13px]">
            <div class="min-w-0 flex-1"><p class="font-medium break-all">{container.name}</p><p class="font-mono text-xs break-all text-muted">{container.image}</p><p class="text-xs text-muted">{container.status}</p></div>
            <State state={container.state} good />
          </li>
        {/each}
      </ul>
    {:else}<p class="px-4 py-3 text-[13px] text-muted">{t('noContainers')}</p>{/if}
  </Section>
</div>
{#if asking}<UpdateApp {details} onclose={() => (asking = false)} />{/if}
