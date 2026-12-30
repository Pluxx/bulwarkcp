<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextArea from '#lib/ui/TextArea.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import SleepSelect from './SleepSelect.svelte';
  import { isReady, type Tool, type Workspace } from './queries.ts';

  const t = messages('coding.add', {
    title: 'Add console', tool: 'Program', folder: 'Folder of the project', folderHelp: 'Below “work”. It is created if it doesn’t exist. A dot stands for “work” itself.',
    sleepHelp: 'Counts while the program writes nothing and nobody looks. Sleeping uses no memory, and an agent goes on with its last conversation when you open it.', missing: 'Install an agent on the page Agents to choose it here.', cancel: 'Cancel', task: 'First task', taskHelp: 'Optional. The agent begins with it as soon as you open the console.',
  });
  let { workspace, tools, onadded, onclose }: { workspace: Workspace; tools: Tool[]; onadded: (id: number) => void; onclose: () => void } = $props();
  const ready = $derived(tools.filter(isReady));
  const first = () => ready.find(({ builtin }) => !builtin)?.id ?? 'shell';
  let tool = $state(first());
  let folder = $state('.');
  /** Work in a shell would be lost, and an agent takes up its conversation again. */
  const usual = $derived(tool === 'shell' ? 0 : 60);
  let chosen = $state<number>();
  let task = $state('');

  const form = new Form(async () => {
    const { id } = await ok(api.POST('/coding/workspaces/{id}/consoles', { params: { path: { id: workspace.id } }, body: { tool, folder: folder.trim(), sleep_minutes: chosen ?? usual, ...(tool !== 'shell' && task.trim() && { task }) } }));
    onadded(id);
    onclose();
  }, ['tool', 'folder', 'task']);
</script>

<Dialog title={t('title')} size="sm" {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <Select label={t('tool')} help={ready.length === 1 ? t('missing') : undefined} bind:value={tool} options={ready.map(({ id, name }) => ({ value: id, label: name }))} error={form.field('tool')} />
    <TextField label={t('folder')} help={t('folderHelp')} bind:value={folder} mono maxlength={200} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('folder')} />
    {#if tool !== 'shell'}<TextArea label={t('task')} help={t('taskHelp')} bind:value={task} maxlength={5000} error={form.field('task')} />{/if}
    <SleepSelect help={t('sleepHelp')} bind:value={() => chosen ?? usual, (minutes) => (chosen = minutes)} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('title')} busy={form.busy} />
  {/snippet}
</Dialog>
