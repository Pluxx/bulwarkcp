<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import type { Place, Snapshot } from './backup.ts';

  const t = messages('backups.note', { title: 'Note for this backup', note: 'Note', help: 'One short line, for example what you changed afterwards.', save: 'Save note', cancel: 'Cancel' });
  let { siteId, place, snapshot, onclose }: { siteId: number; place: Place; snapshot: Snapshot; onclose: () => void } = $props();
  // svelte-ignore state_referenced_locally
  let text = $state(snapshot.note ?? '');
  const form = new Form(async () => {
    await ok(api.POST('/sites/{site_id}/backups/note', { params: { path: { site_id: siteId } }, body: { id: snapshot.id, place, note: text.trim() } }));
    await queryClient.invalidateQueries({ queryKey: keys.sites.sub(siteId, 'backups', place) });
    onclose();
  }, ['note']);
</script>

<Dialog title={t('title')} size="sm" {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <TextField label={t('note')} help={t('help')} bind:value={text} maxlength={200} error={form.field('note')} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('save')} busy={form.busy} />
  {/snippet}
</Dialog>
