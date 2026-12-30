<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';

  const t = messages('coding.branch', {
    title: 'Parallel branch', text: 'Creates a branch in a folder of its own next to {folder}. Add a console for that folder, and two agents work on the project without disturbing each other.',
    branch: 'Name of the branch', help: 'Such as fix/cart. It begins with the last commit.', submit: 'Create branch', cancel: 'Cancel',
  });
  let { workspace, folder, oncreated, onclose }: { workspace: number; folder: string; oncreated: (folder: string) => void; onclose: () => void } = $props();
  let branch = $state('');
  const form = new Form(async () => {
    const created = await ok(api.POST('/coding/workspaces/{id}/git/branch', { params: { path: { id: workspace } }, body: { folder, branch: branch.trim() } }));
    oncreated(created.folder);
    onclose();
  }, ['branch']);
</script>

<Dialog title={t('title')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <p class="text-[13px] text-muted">{t('text', { folder })}</p>
    <TextField label={t('branch')} help={t('help')} bind:value={branch} mono maxlength={100} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('branch')} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('submit')} busy={form.busy} />
  {/snippet}
</Dialog>
