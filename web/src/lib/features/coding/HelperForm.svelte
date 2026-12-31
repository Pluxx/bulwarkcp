<script lang="ts">
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import AgentField from './board/AgentField.svelte';
  import HelperModel from './HelperModel.svelte';
  import { lacksModel, nameProblem, needsModel, type Helper } from './helpers.ts';
  import type { Tool } from './queries.ts';

  const t = messages('coding.helpers.form', {
    add: 'Add a helper', change: 'Change the helper {name}', name: 'Name', nameHelp: 'Small letters, digits and dashes, such as test-ideas. The other agents call it by this name.',
    form: 'Use small letters, digits and dashes, and begin with a letter.', taken: 'Another helper has this name.',
    noModel: 'Name the company and the model, with a slash between them.', when: 'When to ask it', whenHelp: 'Such as “before a hard decision”. The agents read this and decide by it.', noWhen: 'Say when the agents should ask it.',
    submitAdd: 'Add', save: 'Save', cancel: 'Cancel',
  });
  type Props = { old: Helper | undefined; /** What a new one begins with. */ tool: Helper['tool']; others: string[]; tools: Tool[]; save: (helper: Helper) => Promise<unknown>; onclose: () => void };
  let { old, tool, others, tools, save, onclose }: Props = $props();
  // The dialog lives as long as its question.
  // svelte-ignore state_referenced_locally
  let draft = $state<Helper>({ ...(old ?? { name: '', tool, model: '', when: '' }) });
  const form = new Form(async () => {
    const helper = { name: draft.name.trim(), tool: draft.tool, model: draft.model.trim(), when: draft.when.trim() };
    const problem = nameProblem(helper.name, others);
    if (!form.check({ name: problem && t(problem), when: !helper.when && t('noWhen'), model: lacksModel(tools, helper) && t('noModel') })) return;
    await save(helper);
    onclose();
  }, ['name', 'model', 'when']);
</script>

<Dialog title={old ? t('change', { name: old.name }) : t('add')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <TextField label={t('name')} help={t('nameHelp')} bind:value={draft.name} mono maxlength={30} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('name')} />
    <TextField label={t('when')} help={t('whenHelp')} bind:value={draft.when} maxlength={300} autocomplete="off" required error={form.field('when')} />
    <div class="grid items-start gap-4 sm:grid-cols-2">
      <AgentField bind:value={() => draft.tool, (chosen) => (draft.tool = chosen as Helper['tool'])} {tools} error={undefined} />
      <HelperModel bind:value={draft.model} needed={needsModel(tools, draft.tool)} error={form.field('model')} />
    </div>
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t(old ? 'save' : 'submitAdd')} busy={form.busy} />
  {/snippet}
</Dialog>
