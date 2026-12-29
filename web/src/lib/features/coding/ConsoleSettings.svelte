<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import type { Console } from './queries.ts';
  import SleepSelect from './SleepSelect.svelte';

  const t = messages('coding.settings', {
    title: 'Console settings', name: 'Name', nameHelp: 'Empty names it by program and folder.',
    sleepHelp: 'Counts while the program writes nothing and nobody looks. A new time holds from the next time the console wakes up.', save: 'Save', cancel: 'Cancel',
  });
  let { console, onsaved, onclose }: { console: Console; onsaved: () => unknown; onclose: () => void } = $props();
  // The dialog lives as long as its question.
  // svelte-ignore state_referenced_locally
  let title = $state(console.title);
  // svelte-ignore state_referenced_locally
  let minutes = $state(console.sleep_minutes);

  const form = new Form(async () => {
    await ok(api.PUT('/coding/consoles/{id}', { params: { path: { id: console.id } }, body: { title: title.trim(), sleep_minutes: minutes } }));
    onsaved();
    onclose();
  }, ['title']);
</script>

<Dialog title={t('title')} size="sm" {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <TextField label={t('name')} help={t('nameHelp')} bind:value={title} maxlength={60} autocomplete="off" error={form.field('title')} />
    <SleepSelect help={t('sleepHelp')} bind:value={minutes} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('save')} busy={form.busy} />
  {/snippet}
</Dialog>
