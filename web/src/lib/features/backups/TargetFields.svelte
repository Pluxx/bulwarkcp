<script lang="ts" module>
  import { feature } from '#lib/session.svelte.ts';
  import { HOURS, refusal, type Target } from './backup.ts';
  import type { Keep } from './KeepFields.svelte';
  import { planWords as t } from './words.ts';

  type Place = { target_id: number; hour: number };
  const refused = (target: Target) => refusal(target, 'snapshots', feature('cloud')) !== undefined;
  export const targetProblem = (target: Target | undefined) => (!target ? t('noTarget') : refused(target) && t('refused_cloudOff'));
  /** The fields of a plan for snapshots; without a plan the usual ones, at this hour. */
  export const planFields = (plan: (Place & Keep & { enabled: boolean }) | null | undefined, targets: Target[], hour: number): Place & Keep & { enabled: boolean } => ({
    target_id: plan?.target_id ?? (targets.length === 1 && !refused(targets[0]!) ? targets[0]!.id : 0), hour: plan?.hour ?? hour, enabled: plan?.enabled ?? true,
    keep_daily: plan?.keep_daily ?? 7, keep_weekly: plan?.keep_weekly ?? 4, keep_monthly: plan?.keep_monthly ?? 6,
  });
</script>

<script lang="ts">
  import Select from '#lib/ui/Select.svelte';

  /** Where and when a schedule for snapshots backs up. */
  let { values = $bindable(), targets, error }: { values: Place; targets: Target[]; error: (name: string) => string | undefined } = $props();
</script>

<div class="grid items-start gap-4 sm:grid-cols-2">
  <Select label={t('target')} bind:value={values.target_id} options={[{ value: 0, label: t('choose'), disabled: true }, ...targets.map((target) => ({ value: target.id, label: refused(target) ? t('cloudOff', { name: target.name }) : target.name, disabled: refused(target) }))]} required error={error('target_id')} />
  <Select label={t('hour')} help={t('hourHelp')} bind:value={values.hour} options={HOURS} error={error('hour')} />
</div>
