<script lang="ts">
  import { untrack } from 'svelte';
  import { takeFresh } from '#lib/draft.svelte.ts';
  import { api, ok } from '#lib/api/client.ts';
  import type { Target } from '#lib/features/backups/backup.ts';
  import PasswordOnce from '#lib/features/backups/PasswordOnce.svelte';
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
  import PasswordField from '#lib/ui/PasswordField.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import { isPanelPassword, type PanelPlan } from './queries.ts';

  const t = messages('panelBackup.plan', { local: 'This target is on this server. If the server is lost, the backup is lost too.',
    mode: 'Password of this backup', make: 'Made by the panel and shown once', own: 'Choose my own', keep: 'Keep the current one', change: 'Choose a new one', help: 'Only this backup uses it. The target has a password of its own.',
    password: 'Your password', passwordHelp: 'At least 12 characters. The panel never shows it again, so store it outside this server.', newHelp: 'At least 12 characters. The panel never shows it again, so store it outside this server. Copies of the backup that somebody already has still open with the old one.',
    short: 'Use at least 12 characters, without a space at the start or end.', shown: 'Password of the panel’s backup',
  });
  type Source = 'panel' | 'typed';
  /** The fields are a copy: a refresh never overwrites what somebody has changed. */
  let { plan, targets, passwordSet }: { plan: PanelPlan | undefined; targets: Target[]; passwordSet: boolean } = $props();
  const fields = () => ({ ...planFields(plan, targets, 2), source: 'panel' as Source, password: '' });
  // svelte-ignore state_referenced_locally
  const draft = $state(fields());
  const target = $derived(targets.find(({ id }) => id === draft.target_id));
  /** Made by the panel, shown once. */
  let made = $state.raw<{ password: string; repository: string }>();
  let saved = $state(JSON.stringify(draft));
  $effect.pre(() => {
    const fresh = fields();
    untrack(() => {
      saved = takeFresh(draft, saved, fresh);
    });
  });
  guardLeave(() => (JSON.stringify(draft) !== saved ? planWords('leave') : undefined));

  const form = new Form(async () => {
    if (!form.check({ target_id: targetProblem(target), ...keepProblems(draft), password: draft.source === 'typed' && !isPanelPassword(draft.password) && t('short') })) return;
    const { source, password, ...sent } = $state.snapshot(draft);
    const fresh = await ok(api.PUT('/panel-backup', { body: { ...sent, keep_daily: sent.keep_daily!, keep_weekly: sent.keep_weekly!, keep_monthly: sent.keep_monthly!, ...(source === 'typed' && { password }) } }));
    if (fresh.password) made = { password: fresh.password, repository: target!.repository };
    Object.assign(draft, { source: 'panel' as Source, password: '' });
    saved = JSON.stringify({ ...sent, source: 'panel' as Source, password: '' });
    toast(planWords('saved'), { type: 'success' });
    await queryClient.invalidateQueries({ queryKey: keys.panelBackup.all });
  }, ['target_id', 'hour', 'keep_daily', 'keep_weekly', 'keep_monthly', 'password']);
</script>

<form class="grid gap-4 p-4" novalidate onsubmit={form.submit}>
  {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
  <Checkbox label={planWords('enabled')} bind:checked={draft.enabled} />
  <TargetFields bind:values={() => draft, () => {}} {targets} error={(name) => form.field(name)} />
  {#if target?.kind === 'local'}<Notice type="warning">{t('local')}</Notice>{/if}
  <KeepFields bind:values={() => draft, () => {}} error={(name) => form.field(name)} />
  <Select label={t('mode')} help={t('help')} bind:value={draft.source} options={[{ value: 'panel', label: passwordSet ? t('keep') : t('make') }, { value: 'typed', label: passwordSet ? t('change') : t('own') }]} error={draft.source === 'typed' ? undefined : form.field('password')} />
  {#if draft.source === 'typed'}<PasswordField label={t('password')} name="panel-backup-password" autocomplete="new-password" bind:value={draft.password} help={passwordSet ? t('newHelp') : t('passwordHelp')} error={form.field('password')} />{/if}
  <div><SubmitButton label={planWords('save')} busy={form.busy} /></div>
</form>
{#if made}<PasswordOnce name="BulwarkCP" label={t('shown')} {...made} ondone={() => (made = undefined)} />{/if}
