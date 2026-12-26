<script lang="ts">
  import { api, ApiError, ok } from '#lib/api/client.ts';
  import type { Stack } from '#lib/features/docker/stack.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { queryClient } from '#lib/query.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import { callBody, differences, isStopped, pageOptions, type Call, type Change } from './module.ts';

  const t = messages('modules.change', {
    stack: 'For the stack {name}', renewed: 'The proposal has changed in the meantime. Please check it again.', backup: 'A backup is made first. If the stack doesn’t run properly afterwards, it gets back its previous version and its data.', sets: 'What the panel sets', empty: 'empty', apply: 'Apply',
    noPlan: 'This stack has no working schedule for backups, so none is made before this change. If something goes wrong, its data can’t be brought back.', plan: 'Set up backups', without: 'Go on without a backup', restart: 'The stack restarts for this.', commands: 'What is sent to the console', backgroundOn: 'From then on, the panel asks this module every minute whether there is something to do and sends its commands to the app without asking anybody. Only commands that the panel allows for this app are possible.', backgroundOff: 'The work that this module does every minute stops.', cancel: 'Cancel',
  });
  type Props = {
    stack: Stack; module: string; call: Call; change: Change; /** Its button said that something is lost. */ danger?: boolean; onclose: () => void;
    /** The module answers with a page by now. */
    onpage: () => void;
    /** The stack doesn't run any more. */
    onstopped: (error: ApiError) => void;
  };
  let { stack, module, call, change: first, danger, onclose, onpage, onstopped }: Props = $props();
  // svelte-ignore state_referenced_locally
  let change = $state.raw(first);
  let renewed = $state(false);
  let without = $state(false);
  const lines = $derived(change.lines ?? []);
  /** Without a restart nothing is set, so there is nothing to back up. */
  const unprotected = $derived(change.restarts && !change.has_plan);

  const form = new Form(async () => {
    if (unprotected && !without) return;
    const body = { call: callBody(call), change: change.id, without_backup: unprotected };
    try {
      await startJob(ok(api.POST('/stacks/{id}/modules/{module}/apply', { params: { path: { id: stack.id, module } }, body })), { log: 'window', title: change.title });
    } catch (error) {
      if (isStopped(error)) return onstopped(error);
      // The schedule was switched off meanwhile: the new answer knows that and asks for a decision.
      const outdated = error instanceof ApiError && (error.code === 'changed' || (error.code === 'no_backup_plan' && !unprotected));
      if (!outdated) throw error;
      return renew();
    }
    onclose();
  });
  async function renew() {
    const answer = await queryClient.fetchQuery({ ...pageOptions(stack.id, module, call), staleTime: 0 });
    if (!answer.change) return onpage();
    change = answer.change;
    without = false;
    renewed = true;
  }
</script>

<Dialog title={change.title} disposable {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-3 text-[13px]">
    <p class="text-xs text-muted">{t('stack', { name: stack.name })}</p>
    <div role="status" class="empty:hidden">{#if renewed}<Notice type="warning">{t('renewed')}</Notice>{/if}</div>
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    {#if lines.length}<ul class="grid list-disc gap-1 ps-5 break-words">{#each lines as line, i (i)}<li>{line}</li>{/each}</ul>{/if}
    {#each change.warnings ?? [] as warning, i (i)}<Notice type="warning"><p class="break-words">{warning}</p></Notice>{/each}
    {#if change.sets.length}
      <section class="grid gap-1 border border-border p-2 text-xs">
        <h3 class="font-semibold">{t('sets')}</h3>
        <dl class="grid gap-1">{#each change.sets as set (set.name)}<dt class="text-muted break-all">{set.name}</dt><dd class="font-mono break-all">{#each differences(set) as part, i (i)}<span class="block">{part || t('empty')}</span>{/each}</dd>{/each}</dl>
      </section>
    {/if}
    {#if change.commands.length}
      <section class="grid gap-1 border border-border p-2 text-xs">
        <h3 class="font-semibold">{t('commands')}</h3>
        <ol class="grid gap-1">{#each change.commands as command, i (i)}<li><code class="font-mono break-all whitespace-pre-wrap">{command}</code></li>{/each}</ol>
      </section>
    {/if}
    {#if change.background !== undefined}<Notice type={change.background ? 'warning' : 'info'}>{t(change.background ? 'backgroundOn' : 'backgroundOff')}</Notice>{/if}
    {#if unprotected}
      <Notice type="warning"><p>{t('noPlan')} <a class="link" href="/docker/{stack.id}?tab=backups">{t('plan')}</a></p></Notice>
      <Checkbox label={t('without')} bind:checked={without} />
    {:else if change.restarts}<p class="flex items-start gap-2"><Icon name="archive" class="mt-0.5 text-muted" />{t('backup')}</p>{/if}
    {#if change.restarts}<p class="text-muted">{t('restart')}</p>{/if}
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('apply')} {danger} busy={form.busy} disabled={unprotected && !without} />
  {/snippet}
</Dialog>
