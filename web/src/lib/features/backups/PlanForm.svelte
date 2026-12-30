<script lang="ts">
  import { untrack } from 'svelte';
  import { takeFresh } from '#lib/draft.svelte.ts';
  import { createQuery } from '@tanstack/svelte-query';
  import { page } from '$app/state';
  import { api, ok } from '#lib/api/client.ts';
  import { guardLeave } from '#lib/features/sites/leave.ts';
  import { sitesOptions } from '#lib/features/sites/queries.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed, feature } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import { HOURS, isZipPassword, plansOptions, refusal, zipPasswordOf, type Format, type Plan, type Target, type ZipMode } from './backup.ts';
  import PasswordOnce from './PasswordOnce.svelte';
  import KeepFields, { keepProblems } from './KeepFields.svelte';
  import { planWords as t } from './words.ts';
  import ZipPassword from './ZipPassword.svelte';

  /** The fields are a copy: a refresh never overwrites what somebody has changed. */
  let { siteId, site, plan, targets }: { siteId: number; site: string; plan: Plan; targets: Target[] } = $props();
  // svelte-ignore state_referenced_locally
  let encrypted = $state(plan.zip_encrypted ?? false);
  const fields = () => ({
    format: (plan.format ?? 'snapshots') as Format, twice: Boolean(plan.second_target_id), second_target_id: plan.second_target_id ?? 0, zip: (plan.zip_encrypted ? 'keep' : plan.format === 'zip' ? 'none' : 'make') as ZipMode, zip_password: '',
    target_id: plan.target_id || (targets.length === 1 ? targets[0]!.id : 0), hour: plan.hour, enabled: plan.enabled || !plan.target_id,
    keep_daily: plan.keep_daily as number | null, keep_weekly: plan.keep_weekly as number | null, keep_monthly: plan.keep_monthly as number | null,
  });
  // svelte-ignore state_referenced_locally
  const draft = $state(fields());
  let saved = $state(JSON.stringify(draft));
  $effect.pre(() => {
    const fresh = fields();
    untrack(() => {
      saved = takeFresh(draft, saved, fresh);
      encrypted = plan.zip_encrypted ?? false;
    });
  });
  guardLeave(() => (JSON.stringify(draft) !== saved ? t('leave') : undefined));
  /** The panel's own password for the ZIP files, shown once. */
  let made = $state<string>();
  const cloud = feature('cloud');
  const others = $derived(targets.filter(({ id }) => id !== draft.target_id));
  const zipped = $derived(draft.format === 'zip');
  const refused = (id: number) => { const target = targets.find((one) => one.id === id); return target && refusal(target, draft.format, cloud); };
  const choices = (all: Target[]) => [{ value: 0, label: t('choose'), disabled: true }, ...all.map((target) => { const reason = refusal(target, draft.format, cloud); return { value: target.id, label: reason ? t(reason, { name: target.name }) : target.name, disabled: Boolean(reason) }; })];
  const leaves = $derived([draft.target_id, draft.twice ? draft.second_target_id : 0].some((id) => targets.some((target) => target.id === id && target.kind !== 'local')));

  const sites = createQuery(() => sitesOptions());
  const plans = createQuery(() => plansOptions());
  const without = $derived(plans.data && sites.data ? sites.data.filter(({ id }) => id !== siteId && !plans.data.some((other) => other.site_id === id)).length : 0);
  /** "Set a schedule" for all sites without one leads here. */
  let everywhere = $state(page.url.searchParams.has('all'));

  const form = new Form(async () => {
    const reason = refused(draft.target_id);
    const second = draft.twice ? draft.second_target_id : 0;
    const secondReason = refused(second);
    const chosen = draft.zip_password;
    const wrongPassword = zipped && (draft.zip === 'own' ? !isZipPassword(chosen) && t('short') : draft.zip === 'keep' && everywhere && draft.enabled && without > 0 && t('again'));
    if (!form.check({
      target_id: !draft.target_id ? t('noTarget') : reason && t(`refused_${reason}`), zip_password: wrongPassword,
      second_target_id: draft.twice && (!second ? t('noTarget') : second === draft.target_id ? t('same') : secondReason && t(`refused_${secondReason}`)), ...keepProblems(draft),
    })) return;
    const schedule = { target_id: draft.target_id, hour: draft.hour, keep_daily: draft.keep_daily!, keep_weekly: draft.keep_weekly!, keep_monthly: draft.keep_monthly!, format: draft.format, second_target_id: second };
    const sent = $state.snapshot(draft);
    const password = zipped ? zipPasswordOf(draft.zip, chosen) : {};
    const saving = await ok(api.PUT('/sites/{site_id}/backup-plan', { params: { path: { site_id: siteId } }, body: { ...schedule, ...password, enabled: draft.enabled } }));
    made = saving.zip_password;
    if (zipped) encrypted = sent.zip !== 'none';
    const now = { zip: encrypted ? ('keep' as const) : sent.zip, zip_password: '' };
    if (draft.zip === sent.zip && draft.zip_password === sent.zip_password) Object.assign(draft, now);
    saved = JSON.stringify({ ...sent, ...now });
    const shared = made ?? password.zip_password;
    const added = everywhere && draft.enabled && without ? (await ok(api.POST('/backup-plans', { body: { ...schedule, second_target_id: second || undefined, ...(shared && { zip_password: shared }) } }))).length : 0;
    toast(added ? t('savedAll', { count: added + 1 }) : t('saved'), { type: 'success' });
    everywhere = false;
    await Promise.all([queryClient.invalidateQueries({ queryKey: keys.sites.all }), queryClient.invalidateQueries({ queryKey: keys.backupPlans })]);
  }, ['target_id', 'second_target_id', 'format', 'zip_password', 'hour', 'keep_daily', 'keep_weekly', 'keep_monthly']);
</script>

<form class="grid gap-4 p-4" novalidate onsubmit={form.submit}>
  {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
  <Checkbox label={t('enabled')} bind:checked={draft.enabled} />
  <div class="grid items-start gap-4 sm:grid-cols-2">
    <Select label={t('target')} bind:value={draft.target_id} options={choices(targets)} required error={form.field('target_id')} />
    <Select label={t('hour')} help={t('hourHelp')} bind:value={draft.hour} options={HOURS} error={form.field('hour')} />
  </div>
  <fieldset>
    <legend class="label">{t('format')}</legend>
    <div class="grid gap-2">
      {#each ['snapshots', 'zip'] as const as value (value)}
        <label class="choice"><input type="radio" class="checkbox mt-0.5" name="format" {value} bind:group={draft.format} aria-describedby="format-{value}" /><span class="min-w-0"><span class="block text-[13px] font-medium">{t(value)}</span><span id="format-{value}" class="help mt-0 block">{t(`${value}Text`)}</span></span></label>
      {/each}
    </div>
    {#if form.field('format')}<p class="mt-1 text-xs text-danger" role="alert">{form.field('format')}</p>{/if}
  </fieldset>
  {#if zipped}<ZipPassword bind:mode={draft.zip} bind:password={draft.zip_password} {encrypted} {leaves} error={form.field('zip_password')} />{/if}
  <div class="grid gap-3">
    <Checkbox label={t('second')} help={zipped ? t('secondSame') : t('secondTwice')} bind:checked={draft.twice} disabled={!draft.twice && others.length === 0} />
    {#if draft.twice}<Select label={t('secondTarget')} bind:value={draft.second_target_id} options={choices(others)} required error={form.field('second_target_id')} />
    {:else if others.length === 0}<p class="help mt-0">{t('noSecond')} {#if allowed('createBackupTarget')}<a class="link" href="/backups/targets">{t('targets')}</a>{/if}</p>{/if}
    {#if targets.some((target) => refusal(target, draft.format, cloud) === 'cloudOff')}<p class="help mt-0">{t('cloudHint')} {#if allowed('setFeature')}<a class="link" href="/settings/features">{t('features')}</a>{:else}{t('askFeature')}{/if}</p>{/if}
  </div>
  <KeepFields bind:values={() => draft, () => {}} error={(name) => form.field(name)} />
  {#if without && draft.enabled}<Checkbox label={t('all', { count: without })} bind:checked={everywhere} />{/if}
  <div><SubmitButton label={t('save')} busy={form.busy} /></div>
</form>
{#if made}<PasswordOnce name={site} password={made} ondone={() => (made = undefined)} />{/if}
