<script lang="ts">
  import type { Schemas } from '#lib/api/types.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextArea from '#lib/ui/TextArea.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { isTag, saveNotes, splitTags, type Kind } from './notes.ts';

  const t = messages('notes.dialog', {
    title: 'Notes and tags', note: 'Note', siteReaders: 'Everyone with access to this site can read it, its customer too.', stackReaders: 'Everyone with access to this stack can read it.',
    tags: 'Tags', tagsHelp: 'Up to 10, separated by commas: letters, digits, - and _.', badTags: 'Use up to 10 tags of 1 to 24 letters, digits, - or _.', save: 'Save', cancel: 'Cancel',
  });
  let { kind, id, notes, onclose }: { kind: Kind; id: number; notes: Schemas['Notes']; onclose: () => void } = $props();
  // The dialog lives as long as its question.
  // svelte-ignore state_referenced_locally
  let note = $state(notes.note);
  // svelte-ignore state_referenced_locally
  let typed = $state(notes.tags.join(', '));

  const form = new Form(async () => {
    const tags = splitTags(typed);
    if (!form.check({ tags: (tags.length > 10 || !tags.every(isTag)) && t('badTags') })) return;
    await saveNotes(kind, id, { note, tags });
    onclose();
  }, ['note', 'tags']);
</script>

<Dialog title={t('title')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <TextArea label={t('note')} help={t(kind === 'site' ? 'siteReaders' : 'stackReaders')} bind:value={note} rows={6} maxlength={2000} error={form.field('note')} />
    <TextField label={t('tags')} help={t('tagsHelp')} bind:value={typed} autocomplete="off" autocapitalize="off" spellcheck={false} error={form.field('tags')} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('save')} busy={form.busy} />
  {/snippet}
</Dialog>
