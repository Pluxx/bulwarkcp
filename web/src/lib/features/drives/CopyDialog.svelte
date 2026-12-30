<script lang="ts">
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { shortList } from '#lib/features/sites/files/paths.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import { namesOf, type DriveEntry, type Questions } from './drives.ts';

  const t = messages('drives.copy', {
    title: 'Copy to “{folder}”', existing: 'One file with this name is there already: {names}|{count} files with these names are there already: {names}',
    skip: 'Leave them out', skipText: 'What is there stays as it is.', replace: 'Replace them', replaceText: 'The files from the drive take their place. This cannot be undone.',
    runsNames: 'A site could run these files: {names}. Copy them only if you know who wrote them.', steers: 'A coding agent takes instructions from these files: {names}. Copy them only if you know who wrote them.',
    code: 'Copy these files, too', nothing: 'With this choice nothing is left to copy.', copy: 'Copy', anyway: 'Copy anyway', cancel: 'Cancel',
  });
  export type Answer = { names: string[]; overwrite: boolean; code: boolean };
  type Props = { folder: string; asks: Questions; onclose: () => void; send: (answer: Answer) => Promise<void> };
  let { folder, asks, onclose, send }: Props = $props();
  let overwrite = $state(false);
  let code = $state(false);
  /** A question about everything that was chosen needs no choice: its button is the answer. */
  const allExist = $derived(asks.existing.length === asks.able.length);
  const wary = $derived(asks.runs.length + asks.steers.length);
  const allWary = $derived(wary === asks.able.length);
  const answer = $derived({ overwrite: overwrite || allExist, code: code || allWary });
  const names = $derived(namesOf(asks, answer));
  const list = (entries: DriveEntry[]) => shortList(entries.map(({ name }) => name));
  const form = new Form(() => send({ names, ...answer }));
</script>

<Dialog title={t('title', { folder })} size="sm" {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4 text-[13px] [overflow-wrap:anywhere]">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    {#if allExist}
      <p>{t('existing', { count: asks.existing.length, names: list(asks.existing) })} {t('replaceText')}</p>
    {:else if asks.existing.length}
      <fieldset class="grid gap-2">
        <legend class="mb-2">{t('existing', { count: asks.existing.length, names: list(asks.existing) })}</legend>
        {#each [false, true] as value (value)}
          <label class="choice">
            <input type="radio" class="checkbox mt-0.5" name="existing" checked={overwrite === value} onchange={() => (overwrite = value)} aria-describedby="existing-{value}" />
            <span class="min-w-0 flex-1"><span class="block font-medium">{t(value ? 'replace' : 'skip')}</span><span id="existing-{value}" class="help mt-0 block">{t(value ? 'replaceText' : 'skipText')}</span></span>
          </label>
        {/each}
      </fieldset>
    {/if}
    {#if wary}
      <div class="grid gap-2">
        {#if asks.runs.length}<p>{t('runsNames', { names: list(asks.runs) })}</p>{/if}
        {#if asks.steers.length}<p>{t('steers', { names: list(asks.steers) })}</p>{/if}
        {#if !allWary}<Checkbox label={t('code')} bind:checked={code} />{/if}
      </div>
    {/if}
    <div role="status" class="empty:hidden">{#if !names.length}<Notice type="warning">{t('nothing')}</Notice>{/if}</div>
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t(allExist ? 'replace' : allWary ? 'anyway' : 'copy')} busy={form.busy} disabled={!names.length} />
  {/snippet}
</Dialog>
