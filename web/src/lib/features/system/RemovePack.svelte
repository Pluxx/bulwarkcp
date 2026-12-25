<script lang="ts">
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import TextField from '#lib/ui/TextField.svelte';

  const t = messages('system.packs.remove', {
    title: 'Remove the {name}?', titleLeft: 'Delete what the {name} left behind?', gone: 'This is deleted from the server:', program: 'the package itself', keys: 'the API keys of all providers', consents: 'every consent to send data', settings: 'the AI settings: provider, models, budget and the address of your own server',
    stops: 'The assistant and the AI of the log check stop. The log check itself goes on with its fixed rules.', conversations: 'Also delete the conversations of all people with the assistant', keep: 'Otherwise they can still be read until 30 days after their last question.', type: 'Type “{name}” to delete the conversations, too',
    cancel: 'Cancel', remove: 'Remove', removeLeft: 'Delete',
  });
  let { pack, onclose, onremove }: { pack: Schemas['Pack']; onclose: () => void; onremove: (conversations: boolean) => void } = $props();
  const installed = $derived(pack.state !== 'missing');
  let conversations = $state(false);
  let typed = $state('');
  /** Keys can be entered again, conversations are lost. */
  const ready = $derived(!conversations || typed.trim() === pack.title);
</script>

<Dialog
  title={t(installed ? 'title' : 'titleLeft', { name: pack.title })} disposable {onclose}
  onsubmit={(event) => {
    event.preventDefault();
    if (ready) onremove(conversations);
  }}
>
  <div class="grid gap-3 text-[13px]">
    <div>
      <p>{t('gone')}</p>
      <ul class="mt-1 list-disc ps-5">{#if installed}<li>{t('program')}</li>{/if}<li>{t('keys')}</li><li>{t('consents')}</li><li>{t('settings')}</li></ul>
    </div>
    {#if installed}<p>{t('stops')}</p>{/if}
    <Checkbox label={t('conversations')} help={t('keep')} bind:checked={conversations} />
    {#if conversations}<TextField label={t('type', { name: pack.title })} bind:value={typed} mono autocomplete="off" autocapitalize="off" spellcheck={false} />{/if}
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <button type="submit" class="btn btn-danger" disabled={!ready}>{t(installed ? 'remove' : 'removeLeft')}</button>
  {/snippet}
</Dialog>
