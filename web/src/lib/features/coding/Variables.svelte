<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import PasswordField from '#lib/ui/PasswordField.svelte';
  import Section from '#lib/ui/Section.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';

  const t = messages('coding.variables', {
    title: 'Variables', text: 'Every console of the workspace gets these from its next start on, such as a key for an API. So they needn’t be in a project or a conversation. The agents can read them: use keys with few rights.',
    none: 'There is no variable yet.', name: 'Name', value: 'Value', help: 'It is not shown again. The same name replaces the value.', add: 'Save variable', remove: 'Delete', removeOf: 'Delete {name}', question: 'Delete the variable {name}?', warning: 'Consoles that are awake keep it until they start again.',
  });
  let { workspace }: { workspace: number } = $props();
  const query = createQuery(() => ({ queryKey: ['workspace-variables', workspace], queryFn: () => ok(api.GET('/coding/workspaces/{id}/variables', { params: { path: { id: workspace } } })) }));
  let name = $state('');
  let value = $state('');
  const at = (one: string) => ({ params: { path: { id: workspace, name: one } } });
  const form = new Form(async () => {
    await ok(api.PUT('/coding/workspaces/{id}/variables/{name}', { ...at(name.trim()), body: { value } }));
    name = value = '';
    await query.refetch();
  }, ['name', 'value']);
  async function remove(one: string) {
    if (!(await confirmAction({ title: t('question', { name: one }), body: t('warning'), action: t('remove'), danger: true }))) return;
    await attempt(() => ok(api.DELETE('/coding/workspaces/{id}/variables/{name}', at(one))));
    await query.refetch();
  }
</script>

<Section title={t('title')} text={t('text')}>
  <Load {query}>
    {#snippet children(names)}
      {#if names.length}
        <ul class="divide-y divide-border border-b border-border" aria-label={t('title')}>
          {#each names as one (one)}<li class="flex items-center gap-2 px-4 py-2"><code class="me-auto min-w-0 text-xs break-all">{one}</code><button type="button" class="btn btn-sm" aria-label={t('removeOf', { name: one })} onclick={() => remove(one)}>{t('remove')}</button></li>{/each}
        </ul>
      {:else}<p class="px-4 pt-3 text-[13px] text-muted">{t('none')}</p>{/if}
    {/snippet}
  </Load>
  <form class="grid gap-3 px-4 py-3" novalidate onsubmit={form.submit}>
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <div class="grid gap-3 sm:grid-cols-2">
      <TextField label={t('name')} bind:value={() => name, (typed) => (name = typed.toUpperCase())} mono maxlength={64} autocomplete="off" autocapitalize="characters" spellcheck={false} required error={form.field('name')} />
      <PasswordField label={t('value')} help={t('help')} bind:value autocomplete="off" required error={form.field('value')} />
    </div>
    <div><SubmitButton label={t('add')} busy={form.busy} /></div>
  </form>
</Section>
