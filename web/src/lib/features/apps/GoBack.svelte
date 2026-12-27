<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { can } from '#lib/session.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import { hasDatabase, versionOf, type AppDetails, type Release } from './app.ts';

  const t = messages('apps.goBack', {
    title: 'Go back to release {number}?', text: '{name} runs with version {version} and the settings of that release again.', pause: 'Visitors see a maintenance page meanwhile.', noDatabase: 'Files in volumes stay as they are.', stays: 'The database and files in volumes stay as they are. If a newer version changed the database, this one may not fit.',
    variables: 'It starts with the current variables, not with those of that release.',
    question: 'What happens to the database?', keep: 'Keep it as it is', keepText: 'Nothing is lost. If a newer version changed the database, this one may not fit.', load: 'Replace it with the copy of this release', loadText: 'The copy was made when the next release took over.',
    lost: 'Everything that was saved in the database since then is lost. This cannot be undone.', action: 'Go back', actionLoad: 'Go back and replace the database', cancel: 'Cancel',
  });
  let { details, release, onclose }: { details: AppDetails; release: Release; onclose: () => void } = $props();
  const { app, pauses } = $derived(details);
  const database = $derived(hasDatabase(details));
  const uid = $props.id();
  let load = $state(false);
  const form = new Form(async () => {
    await startJob(ok(api.POST('/sites/{site_id}/container-app/releases/{number}/activate', { params: { path: { site_id: app.site_id, number: release.number } }, body: { load_dump: load } })), { log: true });
    onclose();
  });
</script>

{#snippet choice(value: boolean, label: string, text: string)}
  <label class="choice">
    <input type="radio" class="checkbox mt-0.5" name="{uid}-database" {value} bind:group={load} aria-labelledby="{uid}-{value}" aria-describedby="{uid}-{value}-text" />
    <span class="min-w-0 flex-1"><span id="{uid}-{value}" class="block text-[13px] font-medium">{label}</span><span id="{uid}-{value}-text" class="help mt-0 block">{text}</span></span>
  </label>
{/snippet}

<Dialog title={t('title', { number: release.number })} {onclose} onsubmit={form.submit} busy={form.busy} disposable>
  <div class="grid gap-4 text-[13px]">
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <p>{t('text', { name: app.name, version: versionOf(release) })}{#if !can('admin')}{' '}{t('variables')}{/if}{#if pauses}{' '}{t('pause')}{/if}</p>
    {#if database && release.has_dump && can('admin')}
      <fieldset>
        <legend class="label">{t('question')}</legend>
        <div class="grid gap-2">{@render choice(false, t('keep'), t('keepText'))}{@render choice(true, t('load'), t('loadText'))}</div>
      </fieldset>
      <div role="status" class="empty:hidden">{#if load}<Notice type="warning">{t('lost')}</Notice>{/if}</div>
    {:else}<p class="text-muted">{t(database ? 'stays' : 'noDatabase')}</p>{/if}
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('cancel')}</button>
    <SubmitButton label={t(load ? 'actionLoad' : 'action')} danger={load} busy={form.busy} />
  {/snippet}
</Dialog>
