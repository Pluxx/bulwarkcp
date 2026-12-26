<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { takenAt } from '#lib/features/backups/backup.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { bytes, dateTime } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import type { Stack, StackBackup } from './stack.ts';

  const t = messages('docker.restore', {
    title: 'Restore a backup of {name}', from: 'Backup from {time}, snapshot {id}', size: 'Size: {size}', safety: 'A safety copy of the current state is made first. If that fails, nothing is changed.', replaced: 'The volumes and files of {name} are replaced by those of the backup. Everything newer is lost, new files included.', offline: 'The stack is offline until the job is done.', undo: 'To undo it, restore the safety copy. It is then in the list of backups.',
    settings: 'Also settings of that day', settingsHelp: 'Compose file, variables, limits and ports. Otherwise the stack keeps its current ones.', noSettings: 'The settings of that day are not stored on this server, so the stack keeps its current ones.', cancel: 'Cancel', submit: 'Replace with this backup',
  });
  let { stack, backup, onclose }: { stack: Stack; backup: StackBackup; onclose: () => void } = $props();
  let settings = $state(false);
  const form = new Form(async () => {
    await startJob(ok(api.POST('/stacks/{id}/backups/restore', { params: { path: { id: stack.id } }, body: { snapshot: backup.id, settings } })), { log: true });
    onclose();
  });
</script>

<Dialog title={t('title', { name: stack.name })} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4 text-[13px]">
    <p class="text-xs text-muted">{t('from', { time: dateTime(takenAt(backup)), id: backup.id.slice(0, 8) })}{#if backup.size}<br />{t('size', { size: bytes(backup.size) })}{/if}</p>
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <ol class="grid list-decimal gap-1.5 ps-5"><li>{t('safety')}</li><li class="break-words">{t('replaced', { name: stack.name })}</li><li>{t('offline')}</li><li>{t('undo')}</li></ol>
    {#if backup.settings}<Checkbox label={t('settings')} help={t('settingsHelp')} bind:checked={settings} />{:else}<p class="text-muted">{t('noSettings')}</p>{/if}
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('submit')} busy={form.busy} danger />
  {/snippet}
</Dialog>
