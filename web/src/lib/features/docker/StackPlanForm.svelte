<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { HOURS, refusal, type Target } from '#lib/features/backups/backup.ts';
  import KeepFields, { keepProblems } from '#lib/features/backups/KeepFields.svelte';
  import { planWords } from '#lib/features/backups/words.ts';
  import { guardLeave } from '#lib/features/sites/leave.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { feature } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import type { StackPlan } from './stack.ts';

  const t = messages('docker.plan', { stop: 'Stop the stack while it is copied', stopHelp: 'Nobody can use the stack during the copy. If it keeps running instead, a database or game world can be damaged in the backup.' });
  /** The fields are a copy: a refresh never overwrites what somebody types. */
  let { stackId, plan, targets }: { stackId: number; plan: StackPlan | null; targets: Target[] } = $props();
  const cloud = feature('cloud');
  const refused = (target: Target) => refusal(target, 'snapshots', cloud) !== undefined;
  // svelte-ignore state_referenced_locally
  const draft = $state({
    target_id: plan?.target_id ?? (targets.length === 1 && !refused(targets[0]!) ? targets[0]!.id : 0), hour: plan?.hour ?? 4, stop: plan?.stop ?? true, enabled: plan?.enabled ?? true,
    keep_daily: (plan?.keep_daily ?? 7) as number | null, keep_weekly: (plan?.keep_weekly ?? 4) as number | null, keep_monthly: (plan?.keep_monthly ?? 6) as number | null,
  });
  let saved = $state(JSON.stringify(draft));
  guardLeave(() => (JSON.stringify(draft) !== saved ? planWords('leave') : undefined));

  const form = new Form(async () => {
    const target = targets.find(({ id }) => id === draft.target_id);
    if (!form.check({ target_id: !target ? planWords('noTarget') : refused(target) && planWords('refused_cloudOff'), ...keepProblems(draft) })) return;
    const { keep_daily, keep_weekly, keep_monthly, ...rest } = draft;
    await ok(api.PUT('/stacks/{id}/backup-plan', { params: { path: { id: stackId } }, body: { ...rest, keep_daily: keep_daily!, keep_weekly: keep_weekly!, keep_monthly: keep_monthly! } }));
    saved = JSON.stringify(draft);
    toast(planWords('saved'), { type: 'success' });
    await Promise.all([keys.stacks.backupPlan(stackId), keys.stackBackups(stackId)].map((queryKey) => queryClient.invalidateQueries({ queryKey })));
  }, ['target_id', 'hour', 'keep_daily', 'keep_weekly', 'keep_monthly']);
</script>

<form class="grid gap-4 p-4" novalidate onsubmit={form.submit}>
  {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
  <Checkbox label={planWords('enabled')} bind:checked={draft.enabled} />
  <div class="grid items-start gap-4 sm:grid-cols-2">
    <Select label={planWords('target')} bind:value={draft.target_id} options={[{ value: 0, label: planWords('choose'), disabled: true }, ...targets.map((target) => ({ value: target.id, label: refused(target) ? planWords('cloudOff', { name: target.name }) : target.name, disabled: refused(target) }))]} required error={form.field('target_id')} />
    <Select label={planWords('hour')} help={planWords('hourHelp')} bind:value={draft.hour} options={HOURS} error={form.field('hour')} />
  </div>
  <Checkbox label={t('stop')} help={t('stopHelp')} bind:checked={draft.stop} />
  <KeepFields bind:values={() => draft, () => {}} error={(name) => form.field(name)} />
  <div><SubmitButton label={planWords('save')} busy={form.busy} /></div>
</form>
