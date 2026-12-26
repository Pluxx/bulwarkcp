<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { tick } from 'svelte';
  import { goto } from '$app/navigation';
  import { api, ApiError, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { dateTime } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import State from '#lib/ui/State.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import { kindName, mustApply, refreshAfterUndo, revisionOptions, wayBack, type Revision } from './history.ts';
  import Values from './Values.svelte';

  const t = messages('history.one', {
    title: 'Change of {name}', facts: '{kind}, {time}, by {actor}', created: 'This was new.', deleted: 'This was deleted.', nothing: 'No setting to show.', fixed: 'You can’t go back from this change here. Change the settings by hand instead.', undone: 'Undone', close: 'Close', cancel: 'Cancel', back: 'Go back', confirm: 'Go back to the settings before?', will: 'This will change:', same: 'All of these settings are already as they were before.',
    recreated: '“{name}” is created again.', removed: '“{name}” is deleted.', firewall: 'The rules only take effect when you apply them on the page of the firewall. You then have a minute to confirm that everything still works.', firewallDone: 'The rules are as before. Apply them now', done: 'The settings are as before',
    since: 'Nothing was changed, because somebody has changed these settings again since. The list now shows the current values. Go back from the newer change first, or change the settings by hand.',
  });
  let { revision, onclose }: { revision: Revision; onclose: () => void } = $props();
  const query = createQuery(() => revisionOptions(revision.id));
  let asking = $state(false);
  let refused = $state(false);
  let heading = $state<HTMLElement>();
  const now = $derived(query.data?.revision ?? revision);
  const undoable = $derived(now.undoable && !now.undone && allowed('undoRevision'));
  const rows = $derived(wayBack(query.data?.changes ?? []));
  const whole = $derived(now.created || now.deleted);

  async function show(next: boolean) {
    asking = next;
    refused = false;
    form.message = undefined;
    await tick();
    heading?.focus();
  }
  const form = new Form(async () => {
    refused = false;
    try {
      const { job_id } = await ok(api.POST('/revisions/{id}/undo', { params: { path: { id: revision.id } } }));
      if (job_id) await startJob(Promise.resolve({ job_id }));
      else toast(t(mustApply(now) ? 'firewallDone' : 'done'), { type: 'success' });
    } catch (error) {
      if (!(error instanceof ApiError && error.status === 409)) throw error;
      // The list is out of date, too: somebody was faster.
      await queryClient.invalidateQueries({ queryKey: keys.revisions.all });
      if (error.code !== 'changed_since') throw error;
      refused = true;
      return;
    }
    await refreshAfterUndo(now.kind);
    onclose();
    if (mustApply(now)) await goto('/firewall');
  });
</script>

<Dialog title={asking ? t('confirm') : t('title', { name: revision.name || kindName(revision.kind) })} disposable {onclose} onsubmit={asking ? form.submit : undefined} busy={form.busy}>
  <div class="grid gap-3 text-[13px]">
    <p class="[overflow-wrap:anywhere] text-muted outline-none" tabindex="-1" bind:this={heading}>{t('facts', { kind: kindName(now.kind), time: dateTime(now.at), actor: now.actor })}</p>
    {#if now.undone}<p><State state="undone" label={t('undone')} /></p>{/if}
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <div role="status" class="empty:hidden">{#if refused}<Notice type="warning">{t('since')}</Notice>{/if}</div>
    <Load {query} rows={3}>
      {#snippet children({ changes })}
        {#if asking}
          {#if whole}<p class="font-medium">{t(now.created ? 'removed' : 'recreated', { name: now.name })}</p>
          {:else if rows.length}<p class="font-medium">{t('will')}</p>{:else}<p>{t('same')}</p>{/if}
          {#if rows.length && !now.created}<Values {rows} />{/if}
          {#if mustApply(now)}<Notice>{t('firewall')}</Notice>{/if}
        {:else}
          {#if whole}<p class="font-medium">{t(now.created ? 'created' : 'deleted')}</p>{/if}
          {#if changes.length}<Values rows={changes.map(({ field, before, after, later }) => ({ field, from: before, to: after, ...(later !== undefined && { later }) }))} />{:else if !whole}<p>{t('nothing')}</p>{/if}
          {#if !now.undoable && !now.undone && allowed('undoRevision')}<p class="text-muted">{t('fixed')}</p>{/if}
        {/if}
      {/snippet}
    </Load>
  </div>
  {#snippet footer()}
    {#if asking}
      <button type="button" class="btn" onclick={() => show(false)}>{t('cancel')}</button>
      <SubmitButton label={t('back')} busy={form.busy} danger={now.created ?? false} disabled={!undoable || !query.data || (!rows.length && !whole)} />
    {:else}
      <button type="button" class="btn" onclick={onclose}>{t('close')}</button>
      {#if undoable && query.data}<button type="button" class="btn btn-primary" onclick={() => show(true)}>{t('back')}</button>{/if}
    {/if}
  {/snippet}
</Dialog>
