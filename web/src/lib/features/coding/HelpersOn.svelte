<script lang="ts">
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import AgentField from './board/AgentField.svelte';
  import HelperModel from './HelperModel.svelte';
  import HelperNotes from './HelperNotes.svelte';
  import { lacksModel, needsModel, type Helper } from './helpers.ts';
  import type { Tool } from './queries.ts';

  const t = messages('coding.helpers.proposal', {
    title: 'Let agents ask each other', text: 'Two helpers to begin with. You can change them later and add others.',
    review: 'after a larger change, to look for mistakes', second: 'before a hard decision', noModel: 'Name the company and the model, with a slash between them.', on: 'Switch on', cancel: 'Cancel',
  });
  let { proposed, tools, save, onclose }: { proposed: [Helper['tool'], Helper['tool']]; tools: Tool[]; save: (helpers: Helper[]) => Promise<unknown>; onclose: () => void } = $props();
  // The dialog lives as long as its question.
  // svelte-ignore state_referenced_locally
  let helpers = $state<Helper[]>([{ name: 'review', tool: proposed[0], model: '', when: t('review') }, { name: 'second-opinion', tool: proposed[1], model: '', when: t('second') }]);
  const form = new Form(async () => {
    if (!form.check(Object.fromEntries(helpers.map((helper) => [helper.name, lacksModel(tools, helper) && t('noModel')])))) return;
    await save(helpers.map((helper) => ({ ...helper, model: helper.model.trim() })));
    onclose();
  }, ['review', 'second-opinion']);
</script>

<Dialog title={t('title')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <p class="text-[13px] text-muted">{t('text')}</p>
    {#each helpers as helper (helper.name)}
      <div class="grid items-end gap-x-4 gap-y-2 sm:grid-cols-2" role="group" aria-labelledby="helper-{helper.name}">
        <div class="self-center text-[13px]"><p id="helper-{helper.name}" class="font-mono font-medium">{helper.name}</p><p class="text-muted">{helper.when}</p></div>
        <AgentField bind:value={() => helper.tool, (tool) => Object.assign(helper, { tool, model: '' })} {tools} error={undefined} />
        {#if needsModel(tools, helper.tool)}<div class="sm:col-start-2"><HelperModel bind:value={helper.model} needed error={form.field(helper.name)} /></div>{/if}
      </div>
    {/each}
    <Notice type="info"><HelperNotes /></Notice>
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('on')} busy={form.busy} />
  {/snippet}
</Dialog>
