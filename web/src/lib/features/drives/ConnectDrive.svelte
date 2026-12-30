<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { AppDetails } from '#lib/features/backups/cloud.svelte.ts';
  import CloudSignIn, { type Access } from '#lib/features/backups/CloudSignIn.svelte';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { drivesOptions, proposedName, serviceOf, type Drive } from './drives.ts';

  const t = messages('drives.connect', {
    title: 'Connect a drive', service: 'Service', name: 'Name', nameHelp: 'Only you see it, e.g. “Private”.', noName: 'Enter a name.',
    readOnly: 'The panel can look at the files of the drive and copy them. It can’t change or delete anything there.', step: 'Step {n} of {total}', more: 'What others see, and how long the access lasts', own: 'Nobody else in this panel sees your files, not even an owner. Owners see that you connected a drive, and when you last used it.',
    risk: 'Whoever takes over this server could read the whole drive.', unused: 'A drive that nobody uses for 90 days is disconnected.', next: 'Next', cancel: 'Cancel', connected: 'Drive connected', reconnected: 'Drive connected again',
  });
  /** Connects a new drive or, with `again`, renews the access of one. */
  let { again, onclose, onconnected }: { again?: Drive; onclose: () => void; onconnected?: (drive: Drive) => void } = $props();
  let kind = $state<Drive['kind']>('gdrive');
  const drives = createQuery(drivesOptions);
  let ownName = $state<string>();
  /** Good enough to go on without typing. */
  const name = $derived(ownName ?? proposedName(kind, drives.data ?? []));
  /** Going back or looking at the other service loses nothing. */
  const typed = { gdrive: new AppDetails(), onedrive: new AppDetails() };
  let ready = $state(false);

  const form = new Form(async () => {
    ready = form.check({ name: !name.trim() && t('noName') });
  }, ['name']);
  const access: Access = {
    start: (own) => ok(api.POST('/drives/sign-in', { body: again ? { drive_id: again.id, ...own } : { kind, name: name.trim(), ...own } })),
    async finish(address) {
      const drive = await ok(api.POST('/drives/sign-in/finish', { body: { address } }));
      await queryClient.invalidateQueries({ queryKey: keys.drives.all });
      void queryClient.resetQueries({ queryKey: keys.drives.files(drive.id) });
      const done = t(again ? 'reconnected' : 'connected');
      toast(drive.account ? `${done}: ${drive.account}` : done, { type: 'success' });
      onconnected?.(drive);
    },
  };
</script>

{#if !again && !ready}
  <Dialog title={t('title')} size="sm" {onclose} onsubmit={form.submit}>
    <div class="grid gap-4">
      <p class="text-xs text-muted">{t('step', { n: 1, total: 3 })}</p>
      {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
      <Select label={t('service')} bind:value={kind} options={(['gdrive', 'onedrive'] as const).map((value) => ({ value, label: serviceOf(value) }))} />
      <TextField label={t('name')} help={t('nameHelp')} bind:value={() => name, (value) => (ownName = value)} maxlength={60} autocomplete="off" required error={form.field('name')} />
      <Notice>
        <p>{t('readOnly')}</p>
        <p class="mt-1 font-medium">{t('risk')}</p>
      </Notice>
      <details><summary class="min-h-6 cursor-pointer text-[13px] text-muted">{t('more')}</summary><ul class="mt-1 grid list-disc gap-1 ps-5 text-[13px]"><li>{t('own')}</li><li>{t('unused')}</li></ul></details>
    </div>
    {#snippet footer()}
      <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
      <SubmitButton label={t('next')} />
    {/snippet}
  </Dialog>
{:else}
  <CloudSignIn kind={again?.kind ?? kind} again={again?.id} {access} typed={typed[again?.kind ?? kind]} {onclose} onback={again ? undefined : () => (ready = false)} onconnected={onclose} />
{/if}
