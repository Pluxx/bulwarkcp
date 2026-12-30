<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { folderOf } from './git.ts';
  import type { Workspace } from './queries.ts';

  const t = messages('coding.clone', {
    title: 'Clone project', address: 'Address of the repository', addressHelp: 'Such as git@github.com:me/shop.git, or https:// for one that is public.', folder: 'Folder', folderHelp: 'Below “work”. It must not exist yet.',
    key: 'Deploy key', keyHelp: 'Needed for a private repository. Make one under “Deploy keys” and add it there first.', none: 'None', submit: 'Clone', cancel: 'Cancel',
  });
  let { workspace, onclose }: { workspace: Workspace; onclose: () => void } = $props();
  const params = $derived({ path: { id: workspace.id } });
  const projectKeys = createQuery(() => ({ queryKey: ['project-keys', workspace.id], queryFn: () => ok(api.GET('/coding/workspaces/{id}/keys', { params })) }));
  let address = $state('');
  let typed = $state<string>();
  let picked = $state<string>();
  const folder = $derived(typed ?? folderOf(address));
  /** The key that is named like the project is most likely its own. */
  const key = $derived(picked ?? projectKeys.data?.find(({ name }) => name === folderOf(address))?.name ?? '');
  const form = new Form(async () => {
    await startJob(ok(api.POST('/coding/workspaces/{id}/git/clone', { params, body: { address: address.trim(), folder: folder.trim(), key } })), { log: 'window' });
    onclose();
  }, ['address', 'folder', 'key']);
</script>

<Dialog title={t('title')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <TextField label={t('address')} help={t('addressHelp')} bind:value={address} mono maxlength={500} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('address')} />
    <TextField label={t('folder')} help={t('folderHelp')} bind:value={() => folder, (value) => (typed = value)} mono maxlength={200} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('folder')} />
    <Select label={t('key')} help={t('keyHelp')} bind:value={() => key, (value) => (picked = value)} options={[{ value: '', label: t('none') }, ...(projectKeys.data ?? []).map(({ name }) => ({ value: name, label: name }))]} error={form.field('key')} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('submit')} busy={form.busy} />
  {/snippet}
</Dialog>
