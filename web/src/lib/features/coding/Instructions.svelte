<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextArea from '#lib/ui/TextArea.svelte';

  const t = messages('coding.instructions', {
    title: 'Instructions for all agents', text: 'Every agent of the workspace reads this at its start, in each project: your rules for code, tests or commits. An AGENTS.md or CLAUDE.md of a project counts as well.',
    label: 'Instructions', help: 'Empty removes them. A new text holds from the next conversation.', own: 'Has a file of its own and doesn’t read these: {names}', save: 'Save', saved: 'Saved',
  });
  let { workspace }: { workspace: number } = $props();
  const params = $derived({ path: { id: workspace } });
  const query = createQuery(() => ({ queryKey: ['workspace-instructions', workspace], queryFn: () => ok(api.GET('/coding/workspaces/{id}/instructions', { params })), refetchOnWindowFocus: false }));
  /** What somebody has typed. News from the server doesn't replace it. */
  let typed = $state<string>();
  let saved = $state(false);
  const form = new Form(async () => {
    await ok(api.PUT('/coding/workspaces/{id}/instructions', { params, body: { text: typed ?? query.data?.text ?? '' } }));
    await query.refetch();
    typed = undefined;
    saved = true;
  }, ['text']);
</script>

<Section title={t('title')} text={t('text')}>
  <Load {query}>
    {#snippet children(instructions)}
      <form class="grid gap-3 px-4 py-3" novalidate onsubmit={form.submit}>
        {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
        {#if instructions.own.length}<Notice type="info">{t('own', { names: instructions.own.join(', ') })}</Notice>{/if}
        <TextArea label={t('label')} help={t('help')} rows={10} bind:value={() => typed ?? instructions.text, (value) => { typed = value; saved = false; }} maxlength={20000} error={form.field('text')} />
        <div class="flex items-center gap-3"><SubmitButton label={t('save')} busy={form.busy} /><span class="text-[13px] text-muted" role="status">{saved ? t('saved') : ''}</span></div>
      </form>
    {/snippet}
  </Load>
</Section>
