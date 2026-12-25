<script lang="ts">
  import { tick } from 'svelte';
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { bytes, dateTime } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import { copyFolder, takenAt, type Place, type Snapshot } from './backup.ts';

  const t = messages('backups.restore', {
    title: 'Restore a backup of {site}', step: 'Step {n} of 2 · ', from: 'Backup from {time}, {size}', at: 'from {place}', whereTitle: 'Where should it go?', copy: 'Into a copy folder', copyText: 'Unpacks everything into the hidden folder {folder} of the site’s files. The live site is not touched, so you can look first and take over single files or import single databases. The panel removes the folder after 7 days.', live: 'Over the live site', liveText: 'Replaces what the site has now. A safety snapshot of the current state is made first.',
    whatTitle: 'What should be restored?', files: 'Files', filesHelp: 'Files that are not in the backup stay.', databases: 'Databases', databasesHelp: 'Everything written since the backup is lost in them, orders and comments included.', nothing: 'Choose files, databases or both.',
    reviewTitle: 'What happens now', live1: 'A safety snapshot of the current state is made. If that fails, nothing is changed.', liveFiles: 'The files of {site} are replaced by those of the backup.', liveDatabases: 'The databases of {site} are replaced by the dumps in the backup.', live3: 'The site restarts. Visitors may see errors in the meantime.', undo: 'To undo it, restore the safety snapshot. The log names it.',
    unverified: 'The panel has not tested this backup.', next: 'Next', back: 'Back', cancel: 'Cancel', startCopy: 'Unpack into the folder', startLive: 'Restore over the live site',
  });
  let { siteId, site, snapshot, place, from, onclose }: { siteId: number; site: string; snapshot: Snapshot; place: Place; /** Name of the place, if there are two. */ from?: string; onclose: () => void } = $props();
  let step = $state(1);
  let live = $state(false);
  let files = $state(true);
  let databases = $state(false);
  let heading = $state<HTMLElement>();
  const folder = $derived(copyFolder(snapshot));

  async function show(next: number) {
    step = next;
    await tick();
    heading?.focus();
  }
  const form = new Form(async () => {
    if (!form.check({ files: live && !files && !databases && t('nothing') })) return;
    if (live && step === 1) return show(2);
    await startJob(ok(api.POST('/sites/{site_id}/backups/restore', { params: { path: { site_id: siteId } }, body: { snapshot: snapshot.id, place, in_place: live, ...(live && { files, databases }) } })), { log: true });
    onclose();
  }, ['files']);
  const effects = $derived([t('live1'), ...(files ? [t('liveFiles', { site })] : []), ...(databases ? [t('liveDatabases', { site })] : []), t('live3'), t('undo')]);
</script>

<Dialog title={t('title', { site })} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    <p class="text-xs text-muted">{live ? t('step', { n: step }) : ''}{t('from', { time: dateTime(takenAt(snapshot)), size: bytes(snapshot.size) })}{from ? `, ${t('at', { place: from })}` : ''}</p>
    <h3 class="text-[15px] font-semibold outline-none" tabindex="-1" bind:this={heading}>{step === 1 ? t('whereTitle') : t('reviewTitle')}</h3>
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    {#if step === 1}
      <div class="grid gap-2" role="radiogroup" aria-label={t('whereTitle')}>
        {#each [[false, t('copy'), t('copyText', { folder })], [true, t('live'), t('liveText')]] as const as [value, label, text] (label)}
          <label class="choice"><input type="radio" class="checkbox mt-0.5" name="where" {value} bind:group={live} aria-describedby="where-{value}" /><span class="min-w-0"><span class="block text-[13px] font-medium">{label}</span><span id="where-{value}" class="help mt-0 block break-words">{text}</span></span></label>
        {/each}
      </div>
      {#if !live}<p class="text-[13px] text-muted">{t('unverified')}</p>
      {:else}
        <fieldset class="grid gap-1">
          <legend class="label">{t('whatTitle')}</legend>
          <Checkbox label={t('files')} help={t('filesHelp')} bind:checked={files} />
          <Checkbox label={t('databases')} help={t('databasesHelp')} bind:checked={databases} />
          {#if form.field('files')}<p class="text-xs text-danger" role="alert">{form.field('files')}</p>{/if}
        </fieldset>
      {/if}
    {:else}
      <ol class="grid list-decimal gap-1.5 ps-5 text-[13px]">{#each effects as effect (effect)}<li>{effect}</li>{/each}</ol>
      <p class="text-[13px] text-muted">{t('unverified')}</p>
    {/if}
  </div>
  {#snippet footer()}
    {#if step === 1}<button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>{:else}<button type="button" class="btn" onclick={() => show(1)}>{t('back')}</button>{/if}
    <SubmitButton label={!live ? t('startCopy') : step === 1 ? t('next') : t('startLive')} busy={form.busy} danger={live && step === 2} />
  {/snippet}
</Dialog>
