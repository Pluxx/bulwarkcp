<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { page } from '$app/state';
  import { api, ok } from '#lib/api/client.ts';
  import { guardLeave } from '#lib/features/sites/leave.ts';
  import { sitesOptions } from '#lib/features/sites/queries.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed, feature } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { isZipPassword, plansOptions, refusal, zipPasswordOf, type Format, type Plan, type Target, type ZipMode } from './backup.ts';
  import PasswordOnce from './PasswordOnce.svelte';
  import ZipPassword from './ZipPassword.svelte';

  const t = messages('backups.plan', {
    enabled: 'Back up every day', target: 'Target', choose: 'Choose a target', noTarget: 'Choose a backup target.', hour: 'Time', hourHelp: 'In the time zone of the server', keep: 'How many to keep', daily: 'Daily', weekly: 'Weekly', monthly: 'Monthly', keepHelp: 'Older backups are deleted. The newest one of a day, week or month counts.', range: 'Enter {min} to {max}.', save: 'Save schedule', saved: 'Schedule saved', leave: 'Your changes to the schedule are not saved and would be lost.', all: 'Also use it for one other site without a schedule|Also use it for the {count} other sites without a schedule', format: 'Format', snapshots: 'Snapshots (recommended)', snapshotsText: 'Always encrypted. Only what has changed is stored, so they need little space.', zip: 'One ZIP file', zipText: 'Files and databases in one file that opens without the panel. Each ZIP is a full backup and needs more space.',
    second: 'Also send to a second place', secondTwice: 'The site is backed up a second time there. If one of the two fails, the other still works.', secondSame: 'The same file is sent there as well.', secondTarget: 'Second target', noSecond: 'For this, add another target first.', targets: 'Go to targets', same: 'Choose another target for the second backup.',
    snapshotsOnly: '{name} (only snapshots)', cloudOff: '{name} (cloud storage is off)', refused_snapshotsOnly: 'This target takes only snapshots.', refused_cloudOff: 'This target needs the feature “Cloud storage for backups”.', cloudHint: 'Some targets need the feature “Cloud storage for backups”, for ZIP files also S3 and Backblaze B2.', features: 'Go to features', askFeature: 'An owner can switch it on.',
    short: 'Use 12 to 64 letters, digits and signs, without accents and without a space at the start or end.', again: 'The panel can’t show the current password again. Choose a new one for all these sites.', savedAll: 'Schedule saved for one site|Schedule saved for {count} sites',
  });
  /** The fields are a copy: a refresh never overwrites what somebody types. */
  let { siteId, site, plan, targets }: { siteId: number; site: string; plan: Plan; targets: Target[] } = $props();
  // svelte-ignore state_referenced_locally
  let encrypted = $state(plan.zip_encrypted ?? false);
  // svelte-ignore state_referenced_locally
  const draft = $state({
    format: (plan.format ?? 'snapshots') as Format, twice: Boolean(plan.second_target_id), second_target_id: plan.second_target_id ?? 0, zip: (plan.zip_encrypted ? 'keep' : plan.format === 'zip' ? 'none' : 'make') as ZipMode, zip_password: '',
    target_id: plan.target_id || (targets.length === 1 ? targets[0]!.id : 0), hour: plan.hour, enabled: plan.enabled || !plan.target_id,
    keep_daily: plan.keep_daily as number | null, keep_weekly: plan.keep_weekly as number | null, keep_monthly: plan.keep_monthly as number | null,
  });
  let saved = $state(JSON.stringify(draft));
  guardLeave(() => (JSON.stringify(draft) !== saved ? t('leave') : undefined));
  /** The panel's own password for the ZIP files, shown once. */
  let made = $state<string>();
  const cloud = feature('cloud');
  const others = $derived(targets.filter(({ id }) => id !== draft.target_id));
  const zipped = $derived(draft.format === 'zip');
  const refused = (id: number) => { const target = targets.find((one) => one.id === id); return target && refusal(target, draft.format, cloud); };
  const choices = (all: Target[]) => [{ value: 0, label: t('choose'), disabled: true }, ...all.map((target) => { const reason = refusal(target, draft.format, cloud); return { value: target.id, label: reason ? t(reason, { name: target.name }) : target.name, disabled: Boolean(reason) }; })];
  const leaves = $derived([draft.target_id, draft.twice ? draft.second_target_id : 0].some((id) => targets.some((target) => target.id === id && target.kind !== 'local')));
  const KEEP = [['keep_daily', 'daily', 1, 365], ['keep_weekly', 'weekly', 0, 520], ['keep_monthly', 'monthly', 0, 120]] as const;

  const sites = createQuery(() => sitesOptions());
  const plans = createQuery(() => plansOptions());
  const without = $derived(plans.data && sites.data ? sites.data.filter(({ id }) => id !== siteId && !plans.data.some((other) => other.site_id === id)).length : 0);
  /** "Set a schedule" for all sites without one leads here. */
  let everywhere = $state(page.url.searchParams.has('all'));

  const form = new Form(async () => {
    const wrong = KEEP.filter(([field, , min, max]) => !(Number.isInteger(draft[field]) && draft[field]! >= min && draft[field]! <= max));
    const reason = refused(draft.target_id);
    const second = draft.twice ? draft.second_target_id : 0;
    const secondReason = refused(second);
    const chosen = draft.zip_password;
    const wrongPassword = zipped && (draft.zip === 'own' ? !isZipPassword(chosen) && t('short') : draft.zip === 'keep' && everywhere && draft.enabled && without > 0 && t('again'));
    if (!form.check({
      target_id: !draft.target_id ? t('noTarget') : reason && t(`refused_${reason}`), zip_password: wrongPassword,
      second_target_id: draft.twice && (!second ? t('noTarget') : second === draft.target_id ? t('same') : secondReason && t(`refused_${secondReason}`)), ...Object.fromEntries(wrong.map(([field, , min, max]) => [field, t('range', { min, max })])),
    })) return;
    const schedule = { target_id: draft.target_id, hour: draft.hour, keep_daily: draft.keep_daily!, keep_weekly: draft.keep_weekly!, keep_monthly: draft.keep_monthly!, format: draft.format, second_target_id: second };
    const password = zipped ? zipPasswordOf(draft.zip, chosen) : {};
    const saving = await ok(api.PUT('/sites/{site_id}/backup-plan', { params: { path: { site_id: siteId } }, body: { ...schedule, ...password, enabled: draft.enabled } }));
    made = saving.zip_password;
    if (zipped) encrypted = draft.zip !== 'none';
    Object.assign(draft, { zip: encrypted ? 'keep' : draft.zip, zip_password: '' });
    saved = JSON.stringify(draft);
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
    <Select label={t('hour')} help={t('hourHelp')} bind:value={draft.hour} options={Array.from({ length: 24 }, (_, value) => ({ value, label: `${String(value).padStart(2, '0')}:00` }))} error={form.field('hour')} />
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
  <fieldset>
    <legend class="label">{t('keep')}</legend>
    <div class="grid grid-cols-3 items-start gap-3">
      {#each KEEP as [field, label, min, max] (field)}<TextField label={t(label)} type="number" {min} {max} bind:value={draft[field]} error={form.field(field)} />{/each}
    </div>
    <p class="help">{t('keepHelp')}</p>
  </fieldset>
  {#if without && draft.enabled}<Checkbox label={t('all', { count: without })} bind:checked={everywhere} />{/if}
  <div><SubmitButton label={t('save')} busy={form.busy} /></div>
</form>
{#if made}<PasswordOnce name={site} password={made} ondone={() => (made = undefined)} />{/if}
