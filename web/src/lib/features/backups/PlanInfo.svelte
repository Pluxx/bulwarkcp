<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import type { Plan } from './backup.ts';

  const t = messages('backups.planInfo', {
    none: 'No schedule yet. An admin can set it up.', off: 'The schedule is off. An admin can switch it on.', daily: 'Every day at {time}, in the time zone of the server', kept: 'Kept: {daily} daily, {weekly} weekly, {monthly} monthly', zip: 'One ZIP file for each backup, encrypted', zipOpen: 'One ZIP file for each backup, not encrypted', second: 'Each backup is also stored at a second place.', admin: 'An admin sets the schedule.',
  });
  /** The schedule for those who can't change it. */
  let { plan }: { plan: Plan } = $props();
</script>

<div class="grid gap-1 px-4 pb-4 text-[13px]">
  {#if !plan.target_id}<p>{t('none')}</p>
  {:else if !plan.enabled}<p>{t('off')}</p>
  {:else}
    <p>{t('daily', { time: `${String(plan.hour).padStart(2, '0')}:00` })}</p>
    <p>{t('kept', { daily: plan.keep_daily, weekly: plan.keep_weekly, monthly: plan.keep_monthly })}</p>
    {#if plan.format === 'zip'}<p>{plan.zip_encrypted ? t('zip') : t('zipOpen')}</p>{/if}
    {#if plan.second_target_id}<p>{t('second')}</p>{/if}
    <p class="text-muted">{t('admin')}</p>
  {/if}
</div>
