<script lang="ts">
  import { goto } from '$app/navigation';
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import ComposeField from './ComposeField.svelte';
  import EnvFields, { type EnvRow } from './EnvFields.svelte';
  import LimitFields from './LimitFields.svelte';
  import MemoryNeed from './MemoryNeed.svelte';
  import PortFields from './PortFields.svelte';
  import RecipeFields from './RecipeFields.svelte';
  import RecipeNotes from './RecipeNotes.svelte';
  import { fieldProblem, fieldValues, isStackName, recipeIcon, stackName, type Recipe } from './stack.ts';

  const t = messages('docker.create', {
    name: 'Name', nameHelp: 'Lowercase letters and digits. It cannot be changed later.', nameBad: 'Use 1 to 24 lowercase letters and digits, starting with a letter.', nameTaken: 'A stack with this name exists already.', docs: 'Documentation', newTab: '(opens a new tab)', read: 'Read',
    required: 'Fill in this field.', accept: 'You have to accept this.', number: 'Enter a whole number.', range: 'This number is outside the allowed range.', 
    submit: 'Create stack', cancel: 'Cancel', closed: 'Ports of the file stay closed to the internet. You can open them afterwards in the settings of the stack.', noCompose: 'Enter a Compose file.', blocked: 'The Compose file has problems. Fix them and try again.',
  });
  /** Without a recipe: a form for an own Compose file. */
  let { recipe, taken }: { recipe?: Recipe; taken: string[] } = $props();
  // svelte-ignore state_referenced_locally
  const draft = $state({
    name: recipe ? stackName(recipe.id, taken) : '',
    fields: fieldValues(recipe?.fields ?? []),
    limits: { ...(recipe?.limits ?? { memory_mb: 1024, cpu_percent: 100, tasks: 256 }) },
    ports: (recipe?.ports ?? []).map((port) => ({ ...port })),
    compose: 'services:\n  app:\n    image: \n    ports:\n      - "8080:80"\n',
    env: [] as EnvRow[],
  });
  let compose = $state<ComposeField>();

  const form = new Form(async () => {
    const problems = (recipe?.fields ?? []).map((field) => [`field-${field.name}`, fieldProblem(field, draft.fields[field.name] ?? '')] as const);
    if (!form.check({
      name: (!isStackName(draft.name) && t('nameBad')) || (taken.includes(draft.name) && t('nameTaken')),
      compose: !recipe && !draft.compose.trim() && t('noCompose'),
      ...Object.fromEntries(problems.map(([name, problem]) => [name, problem && t(problem)])),
    })) return;
    if (!recipe && !(await compose?.check())) return void form.check({ compose: t('blocked') });
    const { name, limits, ports } = draft;
    const env = draft.env.filter((row) => row.name).map((row) => ({ name: row.name, value: row.value }));
    const created = await ok(api.POST('/stacks', { body: recipe ? { name, limits, ports, recipe: recipe.id, fields: draft.fields } : { name, limits, ports: [], compose: draft.compose, env } }));
    await startJob(Promise.resolve(created), { log: true });
    await queryClient.invalidateQueries({ queryKey: keys.stacks.all });
    await goto(created.stack_id ? `/docker/${created.stack_id}` : '/docker');
  }, ['name', 'limits', 'ports', 'compose', 'env']);
</script>

<form class="card max-w-3xl" novalidate onsubmit={form.submit}>
  <div class="grid gap-6 p-4 sm:p-5">
    {#if recipe}
      <div class="flex items-start gap-3">
        <span class="flex size-9 shrink-0 items-center justify-center rounded-md border border-border"><Icon name={recipeIcon(recipe)} class="size-5 text-muted" /></span>
        <p class="min-w-0 text-[13px] text-muted">{recipe.description} <a class="link whitespace-nowrap" href={recipe.docs} target="_blank" rel="noopener noreferrer">{t('docs')} <span class="sr-only">{t('newTab')}</span></a></p>
      </div>
    {/if}
    {#if recipe}<RecipeNotes {recipe} ports={draft.ports} />{/if}
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <TextField class="max-w-sm" label={t('name')} help={t('nameHelp')} bind:value={draft.name} mono maxlength={24} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('name')} />
    {#if recipe?.fields.length}
      <RecipeFields fields={recipe.fields} bind:values={draft.fields} error={(name) => form.field(`field-${name}`)} />
    {/if}
    {#if recipe}
      <PortFields bind:ports={draft.ports} error={form.field('ports')} />
    {:else}
      <ComposeField bind:this={compose} bind:value={draft.compose} error={form.field('compose')} />
      {#if form.field('ports')}<Notice type="error">{form.field('ports')}</Notice>{/if}
      <p class="-mt-3 text-xs text-muted">{t('closed')}</p>
      <EnvFields bind:env={draft.env} error={form.field('env')} />
    {/if}
    <div>
      <LimitFields bind:limits={draft.limits} min={recipe?.min_memory_mb} error={form.field('limits')} />
      <MemoryNeed mb={draft.limits.memory_mb} class="mt-3 max-w-sm" />
    </div>
  </div>
  <footer class="flex justify-end gap-2 border-t border-border bg-surface-2 px-4 py-3">
    <a class="btn btn-ghost" href="/docker/new">{t('cancel')}</a>
    <SubmitButton label={t('submit')} busy={form.busy} />
  </footer>
</form>
