<script lang="ts">
  import { untrack } from 'svelte';
  import { takeFresh } from '#lib/draft.svelte.ts';
  import { api, ok } from '#lib/api/client.ts';
  import type { Target } from '#lib/features/backups/backup.ts';
  import KeepFields, { keepProblems } from '#lib/features/backups/KeepFields.svelte';
  import TargetFields, { planFields, targetProblem } from '#lib/features/backups/TargetFields.svelte';
  import { planWords } from '#lib/features/backups/words.ts';
  import { guardLeave } from '#lib/features/sites/leave.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import type { StackPlan } from './stack.ts';

  const t = messages('docker.plan', { stop: 'Stop the stack during the backup', stopHelp: 'Nobody can use the stack during the copy. If it keeps running instead, a database or game world can be damaged in the backup.' });
  /** The fields are a copy: a refresh never overwrites what somebody has changed. */
  let { stackId, plan, targets }: { stackId: number; plan: StackPlan | null; targets: Target[] } = $props();
  const fields = () => ({ ...planFields(plan, targets, 4), stop: plan?.stop ?? true });
  // svelte-ignore state_referenced_locally
  const draft = $state(fields());
  let saved = $state(JSON.stringify(draft));
  $effect.pre(() => {
    const fresh = fields();
    untrack(() => {
      saved = takeFresh(draft, saved, fresh);
    });
  });
  guardLeave(() => (JSON.stringify(draft) !== saved ? planWords('leave') : undefined));

  const form = new Form(async () => {
    if (!form.check({ target_id: targetProblem(targets.find(({ id }) => id === draft.target_id)), ...keepProblems(draft) })) return;
    const sent = JSON.stringify(draft);
    const { keep_daily, keep_weekly, keep_monthly, ...rest } = draft;
    await ok(api.PUT('/stacks/{id}/backup-plan', { params: { path: { id: stackId } }, body: { ...rest, keep_daily: keep_daily!, keep_weekly: keep_weekly!, keep_monthly: keep_monthly! } }));
    saved = sent;
    toast(planWords('saved'), { type: 'success' });
    await Promise.all([keys.stacks.backupPlan(stackId), keys.stackBackups(stackId)].map((queryKey) => queryClient.invalidateQueries({ queryKey })));
  }, ['target_id', 'hour', 'keep_daily', 'keep_weekly', 'keep_monthly']);
</script>

<form class="grid gap-4 p-4" novalidate onsubmit={form.submit}>
  {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
  <Checkbox label={planWords('enabled')} bind:checked={draft.enabled} />
  <TargetFields bind:values={() => draft, () => {}} {targets} error={(name) => form.field(name)} />
  <Checkbox label={t('stop')} help={t('stopHelp')} bind:checked={draft.stop} />
  <KeepFields bind:values={() => draft, () => {}} error={(name) => form.field(name)} />
  <div><SubmitButton label={planWords('save')} busy={form.busy} /></div>
</form>
