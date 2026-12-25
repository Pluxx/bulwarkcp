<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ApiError, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { sitesOptions } from '#lib/features/sites/queries.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { jobsPanel, startJob } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { can } from '#lib/session.svelte.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import State from '#lib/ui/State.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { countdown, isRepeatable } from './change.ts';
  import ChangeDiff from './ChangeDiff.svelte';
  import { tierName, type ChangeSet } from './queries.ts';

  const t = messages('changes.card', {
    by: 'Proposed by {who}', assistant: 'the assistant', why: 'Reason given', left: '{time} left to decide', expired: 'The time to decide is over. Nothing was changed.', comment: 'Comment', commentHelp: 'Optional. The agent can read it.', said: 'Comment',
    approve: 'Approve and run', reject: 'Reject', dangerTitle: 'Approve “{summary}”?', dangerBody: 'This deletes or overwrites data and can’t be undone here.', approved: 'Change approved', rejected: 'Change rejected. Nothing was changed.', failed: 'The change failed',
    log: 'Show log', undo: 'Undo', undoTitle: 'Undo “{summary}”?', undoBody: 'The settings from before this change are put back.', undoAction: 'Undo change', similar: 'Allow the same kind of change for an hour', similarHelp: '{agent} may repeat it on this site without asking.', similarServer: '{agent} may repeat it without asking.',
  });
  /** One proposed change: what, why, the difference and the decision. */
  let { change, ondecided }: { change: ChangeSet; ondecided?: (() => void) | undefined } = $props();
  let similar = $state(false);
  const repeatable = $derived(isRepeatable(change) && can('owner'));
  const sites = createQuery(() => sitesOptions());
  const site = $derived(sites.data?.find(({ id }) => id === change.site_id));
  let comment = $state('');
  let working = $state(false);
  let now = $state(Date.now() / 1000);
  const waiting = $derived(change.state === 'pending');
  const left = $derived(change.expires_at - now);

  $effect(() => {
    if (!waiting) return;
    const timer = setInterval(() => (now = Date.now() / 1000), 1000);
    return () => clearInterval(timer);
  });

  /** The server asks for this word again before anything destructive. The list lacks sites in the trash. */
  async function confirmWord(): Promise<string> {
    if (!change.site_id) return change.tool;
    if (site) return site.name;
    try {
      return (await ok(api.GET('/sites/{site_id}', { params: { path: { site_id: change.site_id } } }))).name;
    } catch (error) {
      if (error instanceof ApiError && error.status === 404) return change.tool;
      throw error;
    }
  }
  async function decide(approve: boolean) {
    const { digest } = change; // what the person sees now, not what a refresh brings while the question is open
    let confirm: string | undefined;
    if (change.tier === 'destructive' && approve && !(await attempt(async () => (confirm = await confirmWord())))) return;
    if (confirm && !(await confirmAction({ title: t('dangerTitle', { summary: change.summary }), body: t('dangerBody'), action: t('approve'), danger: true, typed: confirm }))) return;
    working = true;
    await attempt(async () => {
      const result = await ok(api.POST('/change-sets/{id}/decide', { params: { path: { id: change.id } }, body: { approve, comment: comment.trim(), digest, ...(confirm && { confirm }), ...(approve && similar && { similar }) } }));
      ondecided?.();
      if (result.state === 'failed') toast(t('failed'), { type: 'error', detail: result.comment });
      else toast(approve ? t('approved') : t('rejected'), { type: 'success' });
      if (approve && result.job_id) jobsPanel.show(result.job_id);
    });
    working = false;
    await queryClient.invalidateQueries({ queryKey: keys.changeSets.all }); // also when someone else was faster
  }
  async function undo() {
    if (!(await confirmAction({ title: t('undoTitle', { summary: change.summary }), body: t('undoBody'), action: t('undoAction') }))) return;
    await attempt(() => startJob(ok(api.POST('/change-sets/{id}/undo', { params: { path: { id: change.id } } }))));
    await queryClient.invalidateQueries({ queryKey: keys.changeSets.all });
  }
</script>

<article class="card grid grid-cols-1 gap-3 p-4">
  <header class="flex flex-wrap items-start gap-2">
    <div class="min-w-0 flex-1 basis-52">
      <h3 class="text-[15px] font-semibold break-words">{change.summary}</h3>
      <p class="text-xs text-muted">{t('by', { who: change.agent ?? t('assistant') })}, <Time at={change.created_at} />{#if site}{' · '}<a class="link" href="/sites/{site.id}">{site.domain}</a>{/if}</p>
    </div>
    <span class="badge {change.tier === 'destructive' ? 'badge-danger' : ''}">{#if change.tier === 'destructive'}<Icon name="triangle-alert" />{/if}{tierName(change.tier)}</span>
    {#if !waiting}<State state={change.state} />{/if}
  </header>
  {#if change.reason}<p class="text-[13px] break-words"><span class="font-medium">{t('why')}:</span> {change.reason}</p>{/if}
  {#if change.diff}<ChangeDiff diff={change.diff} subject={change.summary} />{/if}
  {#if waiting && left > 0}
    <TextField label={t('comment')} help={t('commentHelp')} maxlength={500} autocomplete="off" bind:value={comment} />
    {#if repeatable}<Checkbox label={t('similar')} help={t(change.site_id ? 'similarHelp' : 'similarServer', { agent: change.agent! })} bind:checked={similar} />{/if}
    <div class="flex flex-wrap items-center gap-2">
      <p class="me-auto flex items-center gap-1.5 text-xs text-muted tabular-nums"><Icon name="clock" class="size-3.5" />{t('left', { time: countdown(left) })}</p>
      <button type="button" class="btn btn-sm" disabled={working} onclick={() => decide(false)}>{t('reject')}</button>
      <button type="button" class="btn btn-sm {change.tier === 'destructive' ? 'btn-danger' : 'btn-primary'}" disabled={working || (change.site_id !== undefined && sites.isPending)} onclick={() => decide(true)}>{t('approve')}</button>
    </div>
  {:else if waiting}
    <p class="text-[13px] text-muted">{t('expired')}</p>
  {:else}
    {#if change.comment}<p class="text-[13px] break-words"><span class="font-medium">{t('said')}:</span> {change.comment}</p>{/if}
    {#if change.job_id || (change.undoable && change.state === 'applied')}
      <div class="flex flex-wrap gap-2">
        {#if change.job_id}<button type="button" class="btn btn-sm" onclick={() => jobsPanel.show(change.job_id)}>{t('log')}</button>{/if}
        {#if change.undoable && change.state === 'applied'}<button type="button" class="btn btn-sm" onclick={undo}><Icon name="rotate-ccw" />{t('undo')}</button>{/if}
      </div>
    {/if}
  {/if}
</article>
