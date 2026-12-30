<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { date } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import { tip } from '#lib/ui/tip.ts';
  import State from '#lib/ui/State.svelte';
  import { checkState, type Target } from './backup.ts';

  const t = messages('backups.check', {
    off: 'Only by hand', weekly: 'Every week', monthly: 'Every month', often: 'How often to check {name}', now: 'Check {name} now', saved: 'Saved',
    load: 'Load databases', loadOf: 'Load databases when checking {name}', loadText: 'Also loads each database dump into a temporary database and removes it again. Needs free space and writes to the disk.',
    never: 'Not checked', good: 'Passed on {date}', open: 'Did not pass or not finished',
  });
  let { target }: { target: Target } = $props();
  const state = $derived(checkState(target));
  const LOOK = { never: 'unknown', good: 'ok', open: 'warning' } as const;

  const save = (days: number, load?: boolean) =>
    attempt(async () => {
      await ok(api.PUT('/backup-targets/{id}/check', { params: { path: { id: target.id } }, body: { days: days as Target['check_days'], ...(load !== undefined && { load }) } }));
      toast(t('saved'), { type: 'success' });
    }).finally(() => queryClient.invalidateQueries({ queryKey: keys.backupTargets }));
  const run = () => attempt(() => startJob(ok(api.POST('/backup-targets/{id}/check', { params: { path: { id: target.id } } })), { log: true }));
</script>

<span class="flex flex-wrap items-center gap-2 [&_.badge]:leading-tight [&_.badge]:whitespace-normal">
  <State state={LOOK[state]} label={state === 'good' ? t('good', { date: date(target.last_check_ok_at) }) : t(state)} />
  {#if allowed('setBackupCheck')}
    <select class="select input-sm w-auto" aria-label={t('often', { name: target.name })} value={target.check_days} onchange={(event) => save(Number(event.currentTarget.value))}>
      <option value={0}>{t('off')}</option>
      <option value={7}>{t('weekly')}</option>
      <option value={30}>{t('monthly')}</option>
    </select>
    <label class="flex items-center gap-1.5 text-[13px]" {...tip(t('loadText'))}>
      <input type="checkbox" class="checkbox" aria-label={t('loadOf', { name: target.name })} checked={target.check_load} onchange={(event) => save(target.check_days, event.currentTarget.checked)} />
      {t('load')}
    </label>
  {/if}
  {#if allowed('runBackupCheck')}<button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('now', { name: target.name })} onclick={run}><Icon name="play" /></button>{/if}
</span>
