<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';

  const t = messages('coding.create', { title: 'Create workspace', name: 'Name', help: 'Projects in the same workspace can read each other.', bad: 'Use 1 to 24 lowercase letters, digits, - and _, starting with a letter and not ending with - or _.', cancel: 'Cancel' });
  let { onclose }: { onclose: () => void } = $props();
  let name = $state('');
  const form = new Form(async () => {
    if (!form.check({ name: !/^[a-z](?:[a-z0-9_-]{0,22}[a-z0-9])?$/.test(name) && t('bad') })) return;
    await startJob(ok(api.POST('/coding/workspaces', { body: { name } })));
    onclose();
  }, ['name']);
</script>

<Dialog title={t('title')} size="sm" {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <TextField label={t('name')} help={t('help')} bind:value={name} mono maxlength={24} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('name')} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('title')} busy={form.busy} />
  {/snippet}
</Dialog>
