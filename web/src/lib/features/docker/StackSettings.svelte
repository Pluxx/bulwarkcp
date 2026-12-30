<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { afterSaving, Draft } from '#lib/draft.svelte.ts';
  import { guardLeave } from '#lib/features/sites/leave.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import ComposeField from './ComposeField.svelte';
  import EnvFields from './EnvFields.svelte';
  import LimitFields from './LimitFields.svelte';
  import PortFields from './PortFields.svelte';
  import RecipeFields from './RecipeFields.svelte';
  import { fieldProblem, settingsOf, type Recipe, type Stack } from './stack.ts';

  const t = messages('docker.settings', {
    save: 'Save and restart', effect: 'Changed containers are started again. If the new version does not start, the previous one comes back.', advanced: 'Edit the Compose file', advancedText: 'For changes the form does not offer. The stack is then your own: it no longer follows the app from the catalog.', simple: 'Back to the simple form', own: 'When you save, this stack stops following the app “{app}” from the catalog. This cannot be undone.', blocked: 'The Compose file has problems. Fix them and try again.', noCompose: 'Enter a Compose file.', required: 'Fill in this field.', accept: 'You have to accept this.', number: 'Enter a whole number.', range: 'This number is outside the allowed range.',
    leave: 'Your changes to the settings are not saved and would be lost.', elsewhere: 'The settings were changed elsewhere since you started editing. Saving would overwrite that.', reload: 'Load the current settings',
  });
  let { stack, app, recipe }: { stack: Stack; app: string; recipe?: Recipe } = $props();
  // svelte-ignore state_referenced_locally
  const input = new Draft(settingsOf(stack, recipe?.fields));
  const draft = $derived(input.value);
  $effect.pre(() => input.follow(settingsOf(stack, recipe?.fields)));
  guardLeave(() => (input.dirty ? t('leave') : undefined));
  const stored = $derived((stack.fields ?? []).filter((field) => field.set).map((field) => field.name));
  let advanced = $state(false);
  const editsFile = $derived(!stack.recipe || advanced);
  let compose = $state<ComposeField>();

  const form = new Form(async () => {
    const sent = $state.snapshot(draft);
    if (editsFile && !draft.compose.trim()) return void form.check({ compose: t('noCompose') });
    if (editsFile && !(await compose?.check())) return void form.check({ compose: t('blocked') });
    const asked = !editsFile && stack.fields ? (recipe?.fields ?? []) : [];
    const problems = asked.map((field) => [`field-${field.name}`, fieldProblem(field, sent.values[field.name] ?? '')] as const);
    if (!form.check(Object.fromEntries(problems.map(([name, problem]) => [name, problem && t(problem)])))) return;
    const env = sent.env.filter((row) => row.name).map(({ name, value }) => ({ name, value }));
    await startJob(ok(api.PUT('/stacks/{id}', { params: { path: { id: stack.id } }, body: { name: stack.name, limits: sent.limits, ports: sent.ports, env, ...(editsFile && { compose: sent.compose }), ...(asked.length && { fields: sent.values }) } })));
    // Values were stored: from now on they are only kept or replaced.
    for (const { name, type } of asked) {
      if (type !== 'password') continue;
      if (draft.values[name] === sent.values[name]) draft.values[name] = '';
      sent.values[name] = '';
    }
    draft.env = afterSaving(draft.env, sent.env);
    input.saved({ ...sent, env: afterSaving(sent.env, sent.env) });
    await queryClient.invalidateQueries({ queryKey: keys.stacks.all });
  }, ['fields', 'limits', 'ports', 'compose', 'env']);
</script>

<form class="card max-w-3xl" novalidate onsubmit={form.submit}>
  <div class="grid gap-6 p-4 sm:p-5">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    {#if !editsFile && recipe?.fields.length && stack.fields}
      <RecipeFields fields={recipe.fields} bind:values={draft.values} {stored} error={(name) => form.field(`field-${name}`)} />
    {/if}
    <PortFields bind:ports={draft.ports} fixed={editsFile} error={form.field('ports')} />
    <LimitFields bind:limits={draft.limits} min={editsFile ? undefined : recipe?.min_memory_mb} error={form.field('limits')} />
    {#if editsFile}
      {#if stack.recipe}
        <Notice type="warning">{t('own', { app })} <button type="button" class="link" onclick={() => (advanced = false)}>{t('simple')}</button></Notice>
      {/if}
      <ComposeField bind:this={compose} bind:value={draft.compose} error={form.field('compose')} />
      <EnvFields bind:env={draft.env} error={form.field('env')} />
    {:else}
      <div class="flex flex-wrap items-center gap-x-4 gap-y-2 rounded-md border border-border px-3 py-2.5">
        <p class="min-w-0 flex-1 basis-60 text-[13px] text-muted">{t('advancedText')}</p>
        <button type="button" class="btn btn-sm" onclick={() => (advanced = true)}><Icon name="file-code" />{t('advanced')}</button>
      </div>
    {/if}
  </div>
  {#if input.elsewhere}<div class="px-4 pb-4 sm:px-5"><Notice type="warning">{t('elsewhere')} <button type="button" class="link" onclick={() => { input.reset(); form.clear(); }}>{t('reload')}</button></Notice></div>{/if}
  <footer class="flex flex-wrap items-center justify-end gap-x-4 gap-y-2 border-t border-border bg-surface-2 px-4 py-3">
    <p class="min-w-0 flex-1 basis-60 text-xs text-muted">{t('effect')}</p>
    <SubmitButton label={t('save')} busy={form.busy} />
  </footer>
</form>
