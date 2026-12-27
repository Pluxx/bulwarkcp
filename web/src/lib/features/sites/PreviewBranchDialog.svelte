<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';

  const t = messages('sites.previewBranch', { title: 'Deploy a branch', branch: 'Branch', help: 'It gets a site of its own. If it has one already, that is brought up to date.', noBranch: 'Enter a branch.', deploy: 'Deploy branch', cancel: 'Cancel' });
  let { id, onclose }: { id: number; onclose: () => void } = $props();
  let branch = $state('');
  const form = new Form(async () => {
    if (!form.check({ branch: !branch.trim() && t('noBranch') })) return;
    await startJob(ok(api.POST('/sites/{site_id}/previews', { params: { path: { site_id: id } }, body: { branch: branch.trim() } })), { log: true });
    onclose();
  }, ['branch']);
</script>

<Dialog title={t('title')} size="sm" {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <TextField label={t('branch')} help={t('help')} bind:value={branch} placeholder="feature/new-menu" mono maxlength={200} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('branch')} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('deploy')} busy={form.busy} />
  {/snippet}
</Dialog>
