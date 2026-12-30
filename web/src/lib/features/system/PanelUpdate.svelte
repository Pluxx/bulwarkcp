<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ApiError, CancelledError, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { onEvent } from '#lib/events/index.svelte.ts';
  import { dateTime, relative } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import PanelUpdatePlan from './PanelUpdatePlan.svelte';
  import { panelUpdateOptions } from './queries.ts';

  type Update = Schemas['PanelUpdate'];
  const t = messages('system.panel', {
    title: 'BulwarkCP', installed: 'Version {version}', offered: 'Version {version} is available.', security: 'It fixes security problems.',
    latest: 'This is the newest version. Checked {when}.', unchecked: 'Not checked for a newer version yet.',
    file: 'Installed from a file, so it can’t look for new versions itself. To update, install a newer package on the server.',
    update: 'Update BulwarkCP', confirmTitle: 'Update to {version}?', action: 'Update now',
    body: 'Your websites keep running. The panel is away for up to a minute. If the new version doesn’t work, the old one comes back by itself; changes made in the panel during those minutes are then lost.',
    busyTitle: 'Something is still running', anyway: 'Update anyway', problem: 'The panel can’t see whether there is a new version.',
    running: 'Updating. The panel goes away for a moment and this page continues by itself.',
    prepare: 'Downloading and checking the new version', install: 'Installing', rollback: 'The new version didn’t work. Going back to the old one', report: 'Finishing',
    updated: 'BulwarkCP is now version {version}.', reload: 'Reload the page',
    rolled_back: 'The update to {version} on {when} didn’t work, so {from} is running again.', unchanged: 'The update to {version} on {when} didn’t start. Nothing was changed.',
    broken: 'The update to {version} on {when} failed, and going back failed too. Run “sudo bulwarkcp update” on the server.', reason: 'Reason: {reason}',
  });
  // Only while an update runs: the panel restarts, so no event can tell when it is over.
  let startedAfter = $state<number>();
  let starter = 0;
  const query = createQuery(() => ({
    ...panelUpdateOptions(),
    refetchInterval: ({ state }: { state: { data: Update | undefined } }) => (state.data?.running || waiting(state.data) ? 3000 : false),
  }));
  const update = $derived(query.data);
  const busy = $derived(update?.running || waiting(update));
  const finished = $derived(startedAfter !== undefined && !busy && update?.last?.outcome === 'updated');

  $effect(() => onEvent('job', ({ data }) => {
    if (data.id === starter && (data.state === 'failed' || data.state === 'canceled')) startedAfter = undefined;
  }));

  function waiting(data: Update | undefined): boolean {
    return startedAfter !== undefined && (data?.last?.finished_at ?? 0) <= startedAfter;
  }
  function describe({ outcome, from, to: version, finished_at }: Schemas['PanelUpdateResult']): string {
    const when = dateTime(finished_at);
    if (outcome === 'rolled_back') return t('rolled_back', { version, when, from });
    return t(outcome === 'broken' ? 'broken' : 'unchanged', { version, when });
  }
  async function start(version: string) {
    if (!(await confirmAction({ title: t('confirmTitle', { version }), body: t('body'), action: t('action') }))) return;
    const send = (force = false) => ok(api.POST('/system/panel-update', { body: { version, ...(force && { force }) } }));
    await attempt(async () => {
      const last = update?.last?.finished_at ?? 0;
      starter = await startJob(send().catch(async (error) => {
        if (!(error instanceof ApiError) || error.code !== 'busy') throw error;
        if (!(await confirmAction({ title: t('busyTitle'), body: error.message, action: t('anyway'), danger: true }))) throw new CancelledError();
        return send(true);
      }), { log: true });
      startedAfter = last;
      void query.refetch(); // begins the polling
    });
  }
</script>

{#if update}
  <Section title={t('title')} text={t('installed', { version: update.installed })}>
    {#snippet actions()}
      {#if update.offered && !busy && allowed('startPanelUpdate')}<button type="button" class="btn btn-sm btn-primary" onclick={() => start(update.offered)}>{t('update')}</button>{/if}
    {/snippet}
    <div class="grid gap-3 p-4 text-[13px]">
      <div role="status">
        {#if busy}
          <p>{t('running')}</p>{#if update.step}<p class="text-muted">{t(update.step)}</p>{/if}
        {:else if finished}
          <Notice type="success">{t('updated', { version: update.installed })} <button type="button" class="link" onclick={() => location.reload()}>{t('reload')}</button></Notice>
        {:else if update.problem}<Notice type="warning"><p>{t('problem')}</p><p class="break-words text-muted">{update.problem}</p></Notice>
        {:else if !update.repository}<p class="text-muted">{t('file')}</p>
        {:else if update.offered}<p>{t('offered', { version: update.offered })} {#if update.security}<strong>{t('security')}</strong>{/if}</p>
        {:else}<p class="text-muted">{update.checked_at ? t('latest', { when: relative(update.checked_at) }) : t('unchecked')}</p>{/if}
      </div>
      {#if !busy && update.last && update.last.outcome !== 'updated'}
        {const last = $derived(update.last)}
        <Notice type={last.outcome === 'broken' ? 'error' : 'warning'}>
          <p>{describe(last)}</p>
          {#if last.reason}<p class="break-words text-muted">{t('reason', { reason: last.reason })}</p>{/if}
        </Notice>
      {/if}
      {#if update.repository}<PanelUpdatePlan plan={update.plan} />{/if}
    </div>
  </Section>
{/if}
