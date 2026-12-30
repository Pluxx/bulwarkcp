<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextArea from '#lib/ui/TextArea.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { repositoriesOptions, type Tool, type Workspace } from '../queries.ts';
  import { refreshBoard } from './actions.ts';
  import AgentField from './AgentField.svelte';
  import { foldersOf, usualAgent, type Card } from './board.ts';
  import FolderField from './FolderField.svelte';

  const t = messages('coding.board.form', {
    new: 'New task', edit: 'Change the task', title: 'Title', text: 'What should be done', textHelp: 'The clearer it is, the better the result: what is wrong, how it should be, and how to check it.',
    waits: 'Nothing starts yet. The task waits on the board until you start it.', add: 'Add to the board', save: 'Save', cancel: 'Cancel', noTitle: 'Enter a title.',
  });
  type Props = { workspace: Workspace; tools: Tool[]; cards: Card[]; /** The one to change; without it a new one is written. */ old?: Schemas['BoardCardText']; onsaved: (id: number) => unknown; onclose: () => void };
  let { workspace, tools, cards, old, onsaved, onclose }: Props = $props();
  const projects = createQuery(() => repositoriesOptions(workspace.id));
  // The dialog lives as long as its question. A new task usually goes where the last one went.
  // svelte-ignore state_referenced_locally
  const last = old?.card ?? cards.toSorted((a, b) => b.id - a.id)[0];
  // svelte-ignore state_referenced_locally
  let draft = $state({ title: old?.card.title ?? '', text: old?.text ?? '', tool: old?.card.tool ?? usualAgent(tools, last?.tool) });
  let chosen = $state(last?.folder);
  const folder = $derived(chosen ?? projects.data?.[0] ?? '.');
  const folders = $derived(foldersOf(projects.data ?? [], workspace.consoles.map((console) => console.folder), cards.map((card) => card.folder)));

  const form = new Form(async () => {
    const title = draft.title.trim();
    if (!form.check({ title: !title && t('noTitle') })) return;
    const body = { title, text: draft.text, tool: draft.tool, folder: folder.trim() };
    let id = old?.card.id;
    if (old) await ok(api.PUT('/coding/cards/{id}', { params: { path: { id: old.card.id } }, body: { version: old.card.version, ...body } }));
    else ({ id } = await ok(api.POST('/coding/workspaces/{id}/cards', { params: { path: { id: workspace.id } }, body })));
    await refreshBoard();
    onsaved(id!);
  }, ['title', 'text', 'tool', 'folder']);
</script>

<Dialog title={t(old ? 'edit' : 'new')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <TextField label={t('title')} bind:value={draft.title} maxlength={200} autocomplete="off" required error={form.field('title')} />
    <TextArea label={t('text')} help={t('textHelp')} rows={7} maxlength={19_000} bind:value={draft.text} error={form.field('text')} />
    <div class="grid items-start gap-4 sm:grid-cols-2">
      <FolderField bind:value={() => folder, (value) => (chosen = value)} {folders} error={form.field('folder')} />
      <AgentField bind:value={draft.tool} {tools} error={form.field('tool')} />
    </div>
    {#if !old}<p class="text-xs text-muted">{t('waits')}</p>{/if}
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t(old ? 'save' : 'add')} busy={form.busy} />
  {/snippet}
</Dialog>
