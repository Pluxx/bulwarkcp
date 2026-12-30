<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { jobsPanel, watchJobs } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import { skippedText } from './skipped.ts';

  const t = messages('sites.bulk', {
    restart: 'Restart sites', backup: 'Back up sites', maintenance_on: 'Switch maintenance on', maintenance_off: 'Switch maintenance off', update_wordpress: 'Update WordPress',
    restartEffect: 'PHP or the app of each site restarts. Sites without either are left out.', backupEffect: 'Each site gets a backup now. Sites without a backup plan are left out.', onEffect: 'Visitors of each site see a maintenance page until you switch it off.', offEffect: 'Each site is shown to visitors again.', updateEffect: 'Each site gets all updates of WordPress, its plugins and themes. Sites with a backup plan are backed up first. Sites without WordPress are left out.',
    sites: 'One site|{count} sites', tooMany: 'Choose at most 100 sites at once.', cancel: 'Cancel', close: 'Close',
    started: 'Started for one site|Started for {count} sites', nothing: 'Nothing was started.', skipped: 'These sites were left out:', jobs: 'Show jobs',
  });
  type Props = { action: Schemas['SiteActionInput']['action']; sites: Schemas['SiteSummary'][]; onclose: () => void; /** Something was started. */ ondone: () => void };
  let { action, sites: given, onclose, ondone }: Props = $props();
  // The choice is cleared behind the dialog, which goes on to say what was left out.
  // svelte-ignore state_referenced_locally
  const sites = given;
  const effect = { restart: 'restartEffect', backup: 'backupEffect', maintenance_on: 'onEffect', maintenance_off: 'offEffect', update_wordpress: 'updateEffect' } as const;
  let result = $state.raw<Schemas['SiteActionResult']>();

  const form = new Form(async () => {
    const answer = await ok(api.POST('/sites/actions', { body: { site_ids: sites.map(({ id }) => id), action } }));
    watchJobs(answer.jobs);
    if (answer.jobs.length) toast(t('started', { count: answer.jobs.length }), { type: 'success', fades: true, action: { label: t('jobs'), run: () => jobsPanel.show() } });
    ondone();
    void queryClient.invalidateQueries({ queryKey: keys.sites.all });
    if (answer.skipped.length) result = answer;
    else onclose();
  });
</script>

{#if result}
  <Dialog title={t(action)} {onclose}>
    <div class="grid gap-3 text-[13px]">
      <p>{result.jobs.length ? t('started', { count: result.jobs.length }) : t('nothing')}</p>
      <Notice type="warning"><p class="font-medium">{t('skipped')}</p><p class="break-words whitespace-pre-line">{skippedText(result.skipped, sites)}</p></Notice>
    </div>
    {#snippet footer()}<button type="button" class="btn" onclick={onclose}>{t('close')}</button>{/snippet}
  </Dialog>
{:else}
  <Dialog title={t(action)} {onclose} onsubmit={form.submit} busy={form.busy}>
    <div class="grid gap-4">
      {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
      {#if sites.length > 100}<Notice type="warning">{t('tooMany')}</Notice>{/if}
      <div>
        <p class="label">{t('sites', { count: sites.length })}</p>
        <!-- Focusable, so the keyboard can scroll it too. -->
        <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
        <ul class="max-h-48 divide-y divide-border overflow-y-auto rounded-md border border-border px-3 text-[13px]" tabindex="0" aria-label={t('sites', { count: sites.length })}>
          {#each sites as site (site.id)}<li class="py-1.5 break-all">{site.domain}</li>{/each}
        </ul>
      </div>
      <p class="text-[13px] text-muted">{t(effect[action])}</p>
    </div>
    {#snippet footer()}
      <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
      <SubmitButton label={t(action)} busy={form.busy} disabled={sites.length > 100} />
    {/snippet}
  </Dialog>
{/if}
