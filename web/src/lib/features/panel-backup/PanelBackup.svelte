<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { lastFailed, targetsOptions } from '#lib/features/backups/backup.ts';
  import { backupWords } from '#lib/features/backups/words.ts';
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Command from '#lib/ui/Command.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import Time from '#lib/ui/Time.svelte';
  import PanelPlanForm from './PanelPlanForm.svelte';
  import PanelSnapshots from './PanelSnapshots.svelte';
  import { panelBackupOptions } from './queries.ts';
  import Rebuild from './Rebuild.svelte';

  const t = messages('panelBackup', {
    title: 'Backups of this panel', text: 'Settings, users, schedules, certificates and all stored passwords. Sites, databases and stacks are not in it: they have their own backups.', noTargetsText: 'The panel is backed up to a target, for example S3 storage.',
    unplanned: 'The panel has no backup yet. Choose a target and save the schedule.', off: 'The schedule is off: the panel is not backed up by itself.', stored: 'Stored at the target: {size}',
    keep: 'Keep the password of this backup outside this server.', keepText: 'Nobody can open the backup without it, and the panel can’t show it again. If it is lost, choose a new one beside the schedule.',
    noPassword: 'This backup has no password of its own yet. Save the schedule: the panel makes one and shows it once.',
    back: 'If this server is lost', have: 'Have the address and the access data of the target ready, and the password of this backup.', step2: 'Install BulwarkCP on a new server.', step3: 'Run this command there. It asks for the rest.', step4: 'Open the panel. It shows here which sites still have to be set up.',
  });
  const targets = createQuery(() => targetsOptions());
  const backup = createQuery(panelBackupOptions);
  const backUp = () => attempt(() => startJob(ok(api.POST('/panel-backup/run')), { log: true }));
</script>

<Rebuild />
<Load query={targets} rows={4}>
  {#snippet children(all)}
    <Load query={backup} rows={4}>
      {#snippet children(state)}
        {const { plan } = $derived(state)}
        {#if all.length === 0 && !plan}
          <div class="card">
            <EmptyState icon="archive" title={backupWords('noTargets')} text={t('noTargetsText')}>{#if allowed('createBackupTarget')}<a class="btn btn-primary" href="/backups/targets">{backupWords('add')}</a>{/if}</EmptyState>
          </div>
        {:else}
          <div class="grid items-start gap-4 xl:grid-cols-[minmax(0,1fr)_26rem]">
            <section class="grid gap-3" aria-labelledby="panel-backups">
              <div class="flex min-h-8 flex-wrap items-center gap-2">
                <h2 id="panel-backups" class="min-w-0 flex-1 text-[15px] font-semibold">{t('title')}</h2>
                {#if plan && allowed('runPanelBackup')}<button type="button" class="btn btn-sm btn-primary" onclick={backUp}><Icon name="archive" />{backupWords('now')}</button>{/if}
              </div>
              <p class="max-w-prose text-[13px] text-muted">{t('text')}</p>
              {#if state.password_set}<Notice type="warning"><strong class="font-semibold">{t('keep')}</strong> {t('keepText')}</Notice>
              {:else if plan}<Notice type="warning">{t('noPassword')}</Notice>{/if}
              {#if plan}
                <div class="flex flex-wrap gap-x-5 gap-y-1 text-[13px] text-muted">
                  <p>{#if state.last_ok_at}{backupWords('last')} <Time at={state.last_ok_at} />{:else}{backupWords('never')}{/if}</p>
                  {#if state.stored_bytes > 0}<p>{t('stored', { size: bytes(state.stored_bytes) })}</p>{/if}
                </div>
                {#if !plan.enabled}<Notice type="warning">{t('off')}</Notice>{/if}
                {#if lastFailed(state)}<Notice type="warning">{backupWords('failed')} <a class="link" href="/jobs">{backupWords('jobs')}</a></Notice>{/if}
                <PanelSnapshots />
              {:else}<Notice type="warning">{t('unplanned')}</Notice>{/if}
            </section>
            <div class="grid gap-4">
              <Section title={backupWords('schedule')}><PanelPlanForm {plan} targets={all} passwordSet={state.password_set} /></Section>
              <Section title={t('back')}>
                <ol class="grid list-decimal gap-2 py-4 ps-9 pe-4 text-[13px]">
                  <li>{t('have')}</li>
                  <li>{t('step2')}</li>
                  <li>{t('step3')}<div class="mt-1.5"><Command value="sudo bulwarkcp restore-panel" /></div></li>
                  <li>{t('step4')}</li>
                </ol>
              </Section>
            </div>
          </div>
        {/if}
      {/snippet}
    </Load>
  {/snippet}
</Load>
