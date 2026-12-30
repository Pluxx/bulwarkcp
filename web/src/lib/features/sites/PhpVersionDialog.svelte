<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { systemOptions } from '#lib/features/system/queries.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { jobsPanel, watchJobs } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import { skippedText } from './skipped.ts';

  const t = messages('sites.phpVersion', {
    title: 'Change the PHP version', sites: 'One site|{count} sites', version: 'PHP version', effect: 'Each site restarts with the new version. One that does not start with it goes back to its old version.', now: 'PHP {version}', noPhp: 'no PHP',
    none: 'No PHP version is installed.', install: 'Install one', choose: 'Choose a version.', submit: 'Change PHP version', cancel: 'Cancel', close: 'Close',
    started: 'One site changes to PHP {version}|{count} sites change to PHP {version}', nothing: 'No site was changed.', skipped: 'These sites stay as they are:', jobs: 'Show jobs',
  });
  type Props = { sites: Schemas['SiteSummary'][]; onclose: () => void; /** Something was started. */ ondone: () => void };
  let { sites: given, onclose, ondone }: Props = $props();
  // The choice is cleared behind the dialog, which goes on to say what was left out.
  // svelte-ignore state_referenced_locally
  const sites = given;
  const system = createQuery(() => systemOptions());
  const versions = $derived((system.data?.php_versions ?? []).toSorted((a, b) => b.localeCompare(a, undefined, { numeric: true })));
  let picked = $state('');
  // Not a $derived to write to: each new answer about the server would take the choice back.
  const version = $derived(versions.includes(picked) ? picked : (versions[0] ?? ''));
  let result = $state.raw<Schemas['PhpVersionChanges']>();

  const form = new Form(async () => {
    if (!form.check({ version: !version && t('choose') })) return;
    const chosen = version;
    const answer = await ok(api.POST('/sites/php-version', { body: { site_ids: sites.map(({ id }) => id), version: chosen } }));
    watchJobs(answer.jobs);
    if (answer.jobs.length) toast(t('started', { count: answer.jobs.length, version: chosen }), { type: 'success', fades: true, action: { label: t('jobs'), run: () => jobsPanel.show() } });
    ondone();
    void queryClient.invalidateQueries({ queryKey: keys.sites.all });
    if (answer.skipped.length) result = answer;
    else onclose();
  }, ['version']);
</script>

{#if result}
  <Dialog title={t('title')} {onclose}>
    <div class="grid gap-3 text-[13px]">
      <p>{result.jobs.length ? t('started', { count: result.jobs.length, version }) : t('nothing')}</p>
      <Notice type="warning"><p class="font-medium">{t('skipped')}</p><p class="break-words whitespace-pre-line">{skippedText(result.skipped, sites)}</p></Notice>
    </div>
    {#snippet footer()}<button type="button" class="btn" onclick={onclose}>{t('close')}</button>{/snippet}
  </Dialog>
{:else}
  <Dialog title={t('title')} {onclose} onsubmit={form.submit} busy={form.busy}>
    <div class="grid gap-4">
      {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
      <Load query={system} rows={2}>
        {#snippet children()}
          {#if versions.length}<Select label={t('version')} bind:value={() => version, (value) => (picked = value)} options={versions.map((value) => ({ value, label: `PHP ${value}` }))} class="max-w-xs" required error={form.field('version')} />
          {:else}<Notice type="warning">{t('none')} <a class="link" href="/system/components">{t('install')}</a></Notice>{/if}
        {/snippet}
      </Load>
      <div>
        <p class="label">{t('sites', { count: sites.length })}</p>
        <!-- Focusable, so the keyboard can scroll it too. -->
        <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
        <ul class="max-h-48 divide-y divide-border overflow-y-auto rounded-md border border-border px-3 text-[13px]" tabindex="0" aria-label={t('sites', { count: sites.length })}>
          {#each sites as site (site.id)}<li class="flex gap-3 py-1.5"><span class="min-w-0 flex-1 break-all">{site.domain}</span><span class="text-muted">{site.php_version ? t('now', { version: site.php_version }) : t('noPhp')}</span></li>{/each}
        </ul>
      </div>
      <p class="text-[13px] text-muted">{t('effect')}</p>
    </div>
    {#snippet footer()}
      <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
      <SubmitButton label={t('submit')} busy={form.busy} disabled={!versions.length} />
    {/snippet}
  </Dialog>
{/if}
