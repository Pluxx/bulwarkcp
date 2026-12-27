<script lang="ts">
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import { startUpdate, updateQuestion } from './actions.ts';
  import type { AppDetails } from './app.ts';

  const t = messages('apps.update', { fresh: 'Build from scratch', freshHelp: 'Takes longer. Choose it after a commit you no longer trust, or when a build behaves strangely.', cancel: 'Cancel' });
  /** The question before an app is built again from its repository. */
  let { details, onclose }: { details: AppDetails; onclose: () => void } = $props();
  const question = $derived(updateQuestion(details));
  let fresh = $state(false);
  const form = new Form(async () => {
    await startUpdate(details.app.site_id, fresh);
    onclose();
  });
</script>

<Dialog title={question.title} size="sm" {onclose} onsubmit={form.submit} busy={form.busy} disposable>
  <div class="grid gap-4 text-[13px]">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <p class="text-muted">{question.body}</p>
    <Checkbox label={t('fresh')} help={t('freshHelp')} bind:checked={fresh} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={question.action} busy={form.busy} />
  {/snippet}
</Dialog>
