<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { afterSaving, Draft } from '#lib/draft.svelte.ts';
  import { refreshSite } from '#lib/features/sites/actions.ts';
  import { guardLeave } from '#lib/features/sites/leave.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import { atField } from './actions.ts';
  import { draftOf, FIELDS, inputOf, problemsOf, type AppDetails } from './app.ts';
  import AppFields from './AppFields.svelte';

  const t = messages('apps.settings', {
    save: 'Save and start', effect: 'The app starts as a new release with these settings. If it doesn’t work, the one from before comes back.', leave: 'Your changes to the settings are not saved and would be lost.', elsewhere: 'The settings were changed elsewhere since you started editing. Saving would overwrite that.', reload: 'Load the current settings',
    oldValues: 'Older releases still have the old values. Delete them if a secret was exposed.', releases: 'Show releases',
    dropTitle: 'Delete the database of {name}?', dropBody: 'You switched the database off. It is deleted with everything in it. This cannot be undone.', drop: 'Save and delete the database',
  });
  let { details, git }: { details: AppDetails; git?: Schemas['GitDeploy'] } = $props();
  const { app } = $derived(details);
  // svelte-ignore state_referenced_locally
  const input = new Draft(draftOf(details, git));
  $effect.pre(() => input.follow(draftOf(details, git)));
  guardLeave(() => (input.dirty ? t('leave') : undefined));

  /** Somebody replaced or removed a value that earlier releases keep. */
  let oldValues = $state(false);

  const form = new Form(async () => {
    const now = input.value;
    const draft = $state.snapshot(now) as typeof now;
    if (!form.check(problemsOf(draft, details.registry_password_set))) return;
    const drop = details.config.database && !draft.config.database;
    if (drop && !(await confirmAction({ title: t('dropTitle', { name: app.name }), body: t('dropBody'), action: t('drop'), danger: true, typed: app.name }))) return;
    const params = { path: { site_id: app.site_id } };
    const [repository, ref] = [draft.repository.trim(), draft.ref.trim()];
    // The repository is stored with the site; the app then builds from it.
    if (draft.config.source === 'git' && (repository !== git?.repository || ref !== git.ref)) await atField(ok(api.PUT('/sites/{site_id}/git', { params, body: { repository, ref, build: [], shared: [], keep: git?.keep || 5 } })));
    await startJob(atField(ok(api.PUT('/sites/{site_id}/container-app', { params, body: { ...inputOf(draft), ...(drop && { delete_database: true }) } }))), { log: true });
    oldValues ||= app.release > 0 && details.env.some((name) => draft.env.find((row) => row.name === name)?.value !== '');
    // Values were stored: from now on they are only kept or replaced.
    if (now.registry_password === draft.registry_password) now.registry_password = '';
    now.env = afterSaving(now.env, draft.env);
    input.saved({ ...draft, registry_password: '', env: afterSaving(draft.env, draft.env) });
    await refreshSite(app.site_id);
  }, FIELDS);
</script>

<form class="grid min-w-0 gap-4" novalidate onsubmit={form.submit}>
  {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
  <AppFields stored={details.config.volumes} passwordStored={details.registry_password_set} bind:draft={input.value} error={(field) => form.field(field)} />
  {#if input.elsewhere}<Notice type="warning">{t('elsewhere')} <button type="button" class="link" onclick={() => { input.reset(); form.clear(); }}>{t('reload')}</button></Notice>{/if}
  <div role="status" class="empty:hidden">{#if oldValues}<Notice>{t('oldValues')} <a class="link" href="/sites/{app.site_id}/app?tab=overview">{t('releases')}</a></Notice>{/if}</div>
  <div class="flex flex-wrap items-center justify-end gap-x-4 gap-y-2">
    <p class="min-w-0 flex-1 basis-60 text-xs text-muted">{t('effect')}</p>
    <SubmitButton label={t('save')} busy={form.busy} />
  </div>
</form>
