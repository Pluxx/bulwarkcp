<script lang="ts">
  import { confirm, type Confirmation } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from './Dialog.svelte';
  import TextField from './TextField.svelte';

  const t = messages('ui.confirm', { cancel: 'Cancel', type: 'Type “{name}” to confirm' });
  let { question }: { question: Confirmation } = $props();
  let typed = $state('');
  const ready = $derived(!question.typed || typed.trim() === question.typed);
</script>

<Dialog
  title={question.title}
  size="sm"
  disposable
  onclose={() => confirm.finish()}
  onsubmit={(event) => {
    event.preventDefault();
    if (ready) confirm.finish('action');
  }}
>
  <p class="text-[13px] text-muted">{question.body}</p>
  {#if question.typed}
    <div class="mt-4"><TextField label={t('type', { name: question.typed })} bind:value={typed} mono autocomplete="off" autocapitalize="off" spellcheck={false} /></div>
  {/if}
  {#snippet footer()}
    <button type="button" class="btn" onclick={() => confirm.finish()}>{t('cancel')}</button>
    {#if question.other}<button type="button" class="btn" onclick={() => confirm.finish('other')}>{question.other}</button>{/if}
    <button type="submit" class="btn {question.danger ? 'btn-danger' : 'btn-primary'}" disabled={!ready}>{question.action}</button>
  {/snippet}
</Dialog>
