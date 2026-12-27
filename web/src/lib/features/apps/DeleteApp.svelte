<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { goto } from '$app/navigation';
  import { api, ok } from '#lib/api/client.ts';
  import { stackPlanOptions } from '#lib/features/docker/stack.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { appOptions } from './app.ts';

  const t = messages('apps.delete', {
    title: 'Delete the app {name}?', deleted: 'This is deleted for good:', backup: 'Make a last backup first', backupHelp: 'If it fails, nothing is deleted. The backup stays at its target.', noPlan: 'This app has no backups, so nothing of it can be brought back.', plan: 'Set up a backup first',
    type: 'Type “{name}” to confirm', action: 'Delete app', cancel: 'Cancel',
  });
  let { siteId, name, onclose }: { siteId: number; name: string; onclose: () => void } = $props();
  const query = createQuery(() => appOptions(siteId));
  const stack = $derived(query.data?.app.stack_id);
  const plan = createQuery(() => ({ ...stackPlanOptions(stack ?? 0), enabled: stack !== undefined }));
  const failed = $derived([query, plan].find(({ isError }) => isError));
  let backup = $state(true);
  let typed = $state('');
  const form = new Form(async () => {
    if (typed.trim() !== name || !query.data || plan.data === undefined) return;
    await startJob(ok(api.DELETE('/sites/{site_id}/container-app', { params: { path: { site_id: siteId }, query: { backup: Boolean(plan.data) && backup } } })), { log: true });
    onclose();
    await goto('/sites');
  });
</script>

<Dialog title={t('title', { name })} {onclose} onsubmit={form.submit} busy={form.busy} disposable>
  {#if failed}<ErrorState error={failed.error} retry={() => failed.refetch()} />
  {:else if !query.data || plan.data === undefined}<Skeleton rows={5} />
  {:else}
    <div class="grid gap-4 text-[13px]">
      {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
      <div><p>{t('deleted')}</p><ul class="mt-1 list-disc ps-5">{#each query.data.deletes as item (item)}<li class="break-words">{item}</li>{/each}</ul></div>
      {#if plan.data}<Checkbox label={t('backup')} help={t('backupHelp')} bind:checked={backup} />
      {:else}<Notice type="warning">{t('noPlan')} <a class="link" href="/docker/{stack}?tab=backups" onclick={onclose}>{t('plan')}</a></Notice>{/if}
      <TextField label={t('type', { name })} data-autofocus mono autocomplete="off" autocapitalize="off" spellcheck={false} bind:value={typed} />
    </div>
  {/if}
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton danger label={t('action')} busy={form.busy} disabled={typed.trim() !== name || !query.data || plan.data === undefined} />
  {/snippet}
</Dialog>
