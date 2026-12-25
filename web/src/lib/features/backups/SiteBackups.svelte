<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { onEvent } from '#lib/events/index.svelte.ts';
  import { limitReached } from '#lib/features/customer/limits.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { isOver, startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import SubTabs from '#lib/ui/SubTabs.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { lastFailed, planOptions, secondFailed, targetsOptions, type Place, type Snapshot, type Target } from './backup.ts';
  import PlaceBackups from './PlaceBackups.svelte';
  import PlanForm from './PlanForm.svelte';
  import PlanInfo from './PlanInfo.svelte';
  import RestoreWizard from './RestoreWizard.svelte';

  const t = messages('backups.site', {
    schedule: 'Schedule', now: 'Back up now', last: 'Last good backup:', never: 'There is no good backup yet.', failed: 'The last run did not finish well.', places: 'Where the backups are', first: 'First place', second: 'Second place', firstState: 'First place, {name}:', secondState: 'Second place, {name}:', secondFailed: 'The second backup did not work the last time. The first one doesn’t depend on it.', jobs: 'Look at the jobs', unplanned: 'This site has no backups. Choose a target and save the schedule.', unplannedAsk: 'This site has no backups. An admin can set them up.', off: 'The schedule is off: this site is not backed up by itself.', noTargets: 'First add a place for backups', noTargetsText: 'Sites are backed up to a target, for example S3 storage.', add: 'Go to targets', ask: 'An admin can add one under Backups, Targets.',
    unverified: 'The panel makes backups but does not test whether they can be restored. Unpack one into a copy folder now and then and look at it.', backups: 'Backups of {site}',
  });
  /** Schedule, snapshots and restore of one site. Give it a key per site. */
  let { siteId, site }: { siteId: number; site: string } = $props();
  const targets = createQuery(() => ({ ...targetsOptions(), enabled: allowed('listBackupTargets') }));
  const plan = createQuery(() => planOptions(siteId));
  const planned = $derived(Boolean(plan.data?.target_id));
  const twice = $derived(Boolean(plan.data?.second_target_id));
  let restoring = $state.raw<{ snapshot: Snapshot; place: Place }>();
  const restore = (snapshot: Snapshot, place: Place) => (restoring = { snapshot, place });
  /** Customers must not learn where the backups go, so for them a place has only its number. */
  const nameOf = (id: number | undefined) => targets.data?.find((target) => target.id === id)?.name;
  const placeName = (place: Place) => nameOf(place === 'first' ? plan.data?.target_id : plan.data?.second_target_id) ?? t(place);

  $effect(() =>
    onEvent('job', ({ data }) => {
      if (data.site_id !== siteId || !data.kind.startsWith('backup.') || !isOver(data.state)) return;
      void queryClient.invalidateQueries({ queryKey: keys.sites.sub(siteId, 'backups') });
      void queryClient.invalidateQueries({ queryKey: keys.sites.sub(siteId, 'backup-plan') });
      void queryClient.invalidateQueries({ queryKey: keys.backupPlans });
    }),
  );
  const reached = $derived(limitReached());
  const backUp = () => attempt(() => startJob(ok(api.POST('/sites/{site_id}/backups', { params: { path: { site_id: siteId } } })), { log: true }));
</script>

{#snippet now()}
  {#if planned && allowed('runBackup') && reached}<p class="text-xs text-muted sm:max-w-sm">{reached}</p>{:else if planned && allowed('runBackup')}<button type="button" class="btn btn-sm btn-primary" onclick={backUp}><Icon name="archive" />{t('now')}</button>{/if}
{/snippet}

{#snippet lastGood(place: Place, at: number | undefined)}
  {const name = $derived(nameOf(place === 'first' ? plan.data?.target_id : plan.data?.second_target_id))}
  <p>{#if twice}<span class="font-medium text-fg">{name ? t(place === 'first' ? 'firstState' : 'secondState', { name }) : `${t(place)}:`}</span>{' '}{/if}{#if at}{t('last')} <Time {at} />{:else}{t('never')}{/if}</p>
{/snippet}

{#snippet backups(all: Target[])}
  <div class="grid items-start gap-4 xl:grid-cols-[minmax(0,1fr)_26rem]">
    <section class="grid gap-3" aria-labelledby="backups-title">
      <div class="flex min-h-8 flex-wrap items-center gap-2">
        <h2 id="backups-title" class="min-w-0 flex-1 text-[15px] font-semibold break-words">{t('backups', { site })}</h2>
        {@render now()}
      </div>
      {#if planned && plan.data}
        <div class="grid gap-1 text-[13px] text-muted">
          {@render lastGood('first', plan.data.last_ok_at)}
          {#if twice}{@render lastGood('second', plan.data.second_last_ok_at)}{/if}
        </div>
        {#if !plan.data.enabled}<Notice type="warning">{t('off')}</Notice>{/if}
        {#if lastFailed(plan.data)}<Notice type="warning">{t('failed')} <a class="link" href="/jobs">{t('jobs')}</a></Notice>{/if}
        {#if secondFailed(plan.data)}<Notice type="warning">{t('secondFailed')} <a class="link" href="/jobs">{t('jobs')}</a></Notice>{/if}
        {#if twice}
          <SubTabs label={t('places')} items={(['first', 'second'] as const).map((id) => ({ id, label: placeName(id) }))}>
            {#snippet children(place)}{#key place}<PlaceBackups {siteId} {place} onrestore={restore} />{/key}{/snippet}
          </SubTabs>
        {:else}<PlaceBackups {siteId} place="first" onrestore={restore} />{/if}
        <p class="flex max-w-prose items-start gap-2 text-xs text-muted"><Icon name="info" class="mt-px size-3.5" />{t('unverified')}</p>
      {:else if plan.data}
        <Notice type="warning">{allowed('setBackupPlan') ? t('unplanned') : t('unplannedAsk')}</Notice>
      {/if}
    </section>
    <Section title={t('schedule')}>
      <Load query={plan} rows={4}>{#snippet children(current)}{#if allowed('setBackupPlan')}<PlanForm {siteId} {site} plan={current} targets={all} />{:else}<PlanInfo plan={current} />{/if}{/snippet}</Load>
    </Section>
  </div>
{/snippet}

{#if allowed('listBackupTargets')}
  <Load query={targets} rows={4}>
    {#snippet children(all)}
      {#if all.length === 0}
        <div class="card">
          <EmptyState icon="archive" title={t('noTargets')} text={allowed('createBackupTarget') ? t('noTargetsText') : t('ask')}>
            {#if allowed('createBackupTarget')}<a class="btn btn-primary" href="/backups/targets">{t('add')}</a>{/if}
          </EmptyState>
        </div>
      {:else}
        {@render backups(all)}
      {/if}
    {/snippet}
  </Load>
{:else}{@render backups([])}{/if}
{#if restoring}<RestoreWizard {siteId} {site} {...restoring} from={twice ? placeName(restoring.place) : undefined} onclose={() => (restoring = undefined)} />{/if}
