<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { onEvent } from '#lib/events/index.svelte.ts';
  import { lastFailed, targetsOptions } from '#lib/features/backups/backup.ts';
  import { backupWords } from '#lib/features/backups/words.ts';
  import { bytes } from '#lib/format.ts';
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
  import Time from '#lib/ui/Time.svelte';
  import { stackPlanOptions, type Stack, type StackBackup, type StackPlan } from './stack.ts';
  import StackBackupTable from './StackBackupTable.svelte';
  import StackPlanForm from './StackPlanForm.svelte';
  import StackRestore from './StackRestore.svelte';

  const t = messages('docker.backups', {
    text: 'Volumes, Compose file and variables. Images are not in it, Docker downloads them again.', noTargetsText: 'Stacks are backed up to a target, for example S3 storage.', unplanned: 'This stack has no backups. Choose a target and save the schedule.', off: 'The schedule is off: this stack is not backed up by itself.', stored: 'Stored at the target: {size}', unverified: 'The panel makes backups but does not test whether they can be restored.',
    nowTitle: 'Back up {name} now?', nowBody: 'The stack stops while it is copied and starts again afterwards. Nobody can use it in the meantime.', nowAction: 'Stop and back up',
  });
  let { stack }: { stack: Stack } = $props();
  const targets = createQuery(() => targetsOptions());
  const plan = createQuery(() => stackPlanOptions(stack.id));
  let restoring = $state.raw<StackBackup>();

  $effect(() =>
    onEvent('job', ({ data }) => {
      if (data.stack_id !== stack.id || !isOver(data.state)) return;
      void queryClient.invalidateQueries({ queryKey: keys.stackBackups(stack.id) });
      void queryClient.invalidateQueries({ queryKey: keys.stacks.backupPlan(stack.id) });
    }),
  );
  async function backUp({ stop }: StackPlan) {
    if (stop && stack.state === 'active' && !(await confirmAction({ title: t('nowTitle', { name: stack.name }), body: t('nowBody'), action: t('nowAction') }))) return;
    await attempt(() => startJob(ok(api.POST('/stacks/{id}/backups', { params: { path: { id: stack.id } } })), { log: true }));
  }
</script>

<Load query={targets} rows={4}>
  {#snippet children(all)}
    {#if all.length === 0 && !plan.data}
      <div class="card">
        <EmptyState icon="archive" title={backupWords('noTargets')} text={allowed('createBackupTarget') ? t('noTargetsText') : backupWords('ask')}>
          {#if allowed('createBackupTarget')}<a class="btn btn-primary" href="/backups/targets">{backupWords('add')}</a>{/if}
        </EmptyState>
      </div>
    {:else}
      <Load query={plan} rows={4}>
        {#snippet children(current)}
          <div class="grid items-start gap-4 xl:grid-cols-[minmax(0,1fr)_26rem]">
            <section class="grid gap-3" aria-labelledby="backups-title">
              <div class="flex min-h-8 flex-wrap items-center gap-2">
                <h2 id="backups-title" class="min-w-0 flex-1 text-[15px] font-semibold break-words">{backupWords('backups', { site: stack.name })}</h2>
                {#if current && allowed('runStackBackup')}<button type="button" class="btn btn-sm btn-primary" onclick={() => backUp(current)}><Icon name="archive" />{backupWords('now')}</button>{/if}
              </div>
              <p class="max-w-prose text-[13px] text-muted">{t('text')}</p>
              {#if current}
                <div class="flex flex-wrap gap-x-5 gap-y-1 text-[13px] text-muted">
                  <p>{#if current.last_ok_at}{backupWords('last')} <Time at={current.last_ok_at} />{:else}{backupWords('never')}{/if}</p>
                  {#if current.stored_bytes}<p>{t('stored', { size: bytes(current.stored_bytes) })}</p>{/if}
                </div>
                {#if !current.enabled}<Notice type="warning">{t('off')}</Notice>{/if}
                {#if lastFailed(current)}<Notice type="warning">{backupWords('failed')} <a class="link" href="/jobs">{backupWords('jobs')}</a></Notice>{/if}
                <StackBackupTable stackId={stack.id} onrestore={(backup) => (restoring = backup)} />
                <p class="flex max-w-prose items-start gap-2 text-xs text-muted"><Icon name="info" class="mt-px size-3.5" />{t('unverified')}</p>
              {:else}<Notice type="warning">{t('unplanned')}</Notice>{/if}
            </section>
            <Section title={backupWords('schedule')}><StackPlanForm stackId={stack.id} plan={current} targets={all} /></Section>
          </div>
        {/snippet}
      </Load>
    {/if}
  {/snippet}
</Load>
{#if restoring}<StackRestore {stack} backup={restoring} onclose={() => (restoring = undefined)} />{/if}
