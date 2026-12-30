<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { bytes, dateTime } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { allowed, confirmDownload } from '#lib/session.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import { dumpsOptions, dumpUrl, restoredDumpsOptions, type Database } from './queries.ts';

  const t = messages('databases.import', {
    title: 'Import into {name}', effect: 'The dump is loaded over the current data: tables with the same names are replaced. A dump of the current state is written to the backups folder first.',
    found: 'Dumps in the backups folder', none: 'The backups folder of the site holds no dump. Upload one with the file manager or enter its path.', truncated: 'Only the newest ones are listed. Enter the path of an older one.', download: 'Download {name}', path: 'Path of the dump', pathHelp: 'Inside the site’s folder, below app/ or backups/', noPath: 'Choose a dump or enter its path.',
    restored: 'Dumps in unpacked backups', older: 'Need the state of an older backup?', unpack: 'Unpack it into a copy folder first',
    submit: 'Import dump', cancel: 'Cancel', loading: 'Looking for dumps…',
  });
  let { database, siteId, onclose }: { database: Database; siteId: number; onclose: () => void } = $props();
  const dumps = createQuery(() => dumpsOptions(siteId));
  const restored = createQuery(() => restoredDumpsOptions(siteId));
  let path = $state('');

  const form = new Form(async () => {
    const wanted = path.trim().replace(/^\/+/, '');
    if (!form.check({ path: !wanted && t('noPath') })) return;
    await startJob(ok(api.POST('/databases/{id}/import', { params: { path: { id: database.id } }, body: { path: wanted } })), { log: true });
    onclose();
  }, ['path']);
</script>

{#snippet choices(legend: string, list: Schemas['Dump'][], truncated: boolean)}
  <fieldset>
    <legend class="label">{legend}</legend>
    <div class="grid max-h-56 gap-px overflow-y-auto rounded-md border border-border p-1">
      {#each list as { path: dump, size, modified_at } (dump)}
        {const name = $derived(dump.slice(dump.lastIndexOf('/') + 1))}
        <div class="flex items-center gap-1 hover:bg-surface-3">
          <label class="flex min-h-8 min-w-0 flex-1 cursor-pointer items-center gap-2 px-2 py-1 text-[13px]">
            <input type="radio" class="checkbox" name="dump" value={dump} bind:group={path} />
            <span class="min-w-0 flex-1"><span class="block font-mono text-xs break-all">{name}</span><span class="text-xs text-muted">{dateTime(modified_at)}, {bytes(size)}</span></span>
          </label>
          <a class="btn btn-ghost btn-sm btn-icon" href={dumpUrl(siteId, dump)} download={name} onclick={dump.startsWith('app/') ? undefined : confirmDownload} aria-label={t('download', { name })}><Icon name="download" /></a>
        </div>
      {/each}
    </div>
    {#if truncated}<p class="help">{t('truncated')}</p>{/if}
  </fieldset>
{/snippet}

<Dialog title={t('title', { name: database.name })} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    <Notice type="warning">{t('effect')}</Notice>
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    {#if dumps.isPending}
      <p class="text-[13px] text-muted" role="status">{t('loading')}</p>
    {:else if dumps.isError}
      <div class="rounded-md border border-border"><ErrorState error={dumps.error} retry={() => dumps.refetch()} /></div>
    {:else if dumps.data.dumps.length}
      {@render choices(t('found'), dumps.data.dumps, dumps.data.truncated)}
    {:else}
      <p class="text-[13px] text-muted">{t('none')}</p>
    {/if}
    {#if restored.data?.length}{@render choices(t('restored'), restored.data, false)}
    {:else if restored.data && allowed('restoreBackup')}<p class="text-[13px] text-muted">{t('older')} <a class="link" href="/backups?site={siteId}" onclick={onclose}>{t('unpack')}</a></p>{/if}
    <TextField label={t('path')} help={t('pathHelp')} bind:value={path} mono autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('path')} />
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t('submit')} busy={form.busy} danger />
  {/snippet}
</Dialog>
