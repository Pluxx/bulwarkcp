<script lang="ts">
  import { onDestroy, tick } from 'svelte';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { jobOver, startJob } from '#lib/jobs.svelte.ts';
  import { queryClient } from '#lib/query.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import { errorText } from '#lib/toast.svelte.ts';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import { fits, sendSavegame } from './savegame.ts';
  import { stackPlanOptions, type Stack } from './stack.ts';

  const t = messages('docker.savegame', {
    title: 'Savegame', choose: 'Upload a savegame', start: 'Start the stack to upload a savegame.', wrong: 'Choose a file that ends with {extensions}.', empty: 'This file is empty.', sending: 'Uploading {name}', of: '{sent} of {size}', cancel: 'Cancel',
    replace: 'Replace the world with {name}?', saved: 'The stack is backed up first. Then the game stops, gets the savegame and starts again. If it does not run with it, the world from before comes back.', unsaved: 'This stack has no backup plan: once the game runs with the savegame, the world from before is gone. The game stops for the change. If it does not run with the savegame, the world from before comes back.', action: 'Replace the world',
    download: 'Download the savegame', stops: 'The game stops for a moment, so that the copy is complete. Players are disconnected.', copy: 'Stop and copy', copying: 'The savegame is being copied. The download starts by itself.', again: 'Save the file',
  });
  let { stack, savegame }: { stack: Stack; savegame: Schemas['RecipeSavegame'] } = $props();
  let upload = $state<{ name: string; size: number; sent: number }>();
  let problem = $state('');
  let abort: AbortController | undefined;
  onDestroy(() => abort?.abort());

  const url = $derived(`/api/stacks/${stack.id}/savegame`);
  let copying = $state(false);
  let ready = $state(false);
  let link = $state<HTMLAnchorElement>();
  async function copy() {
    if (!(await confirmAction({ title: t('download'), body: t('stops'), action: t('copy') }))) return;
    problem = '';
    ready = false;
    copying = true;
    try {
      const id = await startJob(ok(api.POST('/stacks/{id}/savegame/copy', { params: { path: { id: stack.id } } })));
      await jobOver(id);
      const { job } = await ok(api.GET('/jobs/{id}', { params: { path: { id } } }));
      ready = job.state === 'done';
    } catch (error) {
      problem = errorText(error) ?? '';
    } finally {
      copying = false;
    }
    await tick();
    link?.click();
  }

  async function choose(event: Event & { currentTarget: HTMLInputElement }) {
    const file = event.currentTarget.files?.[0];
    event.currentTarget.value = '';
    if (!file || upload) return;
    problem = '';
    if (!fits(file.name, savegame.extensions)) return void (problem = t('wrong', { extensions: savegame.extensions.join(', ') }));
    if (!file.size) return void (problem = t('empty'));
    const { signal } = (abort = new AbortController());
    try {
      const plan = await queryClient.fetchQuery(stackPlanOptions(stack.id));
      if (!(await confirmAction({ title: t('replace', { name: file.name }), body: t(plan ? 'saved' : 'unsaved'), action: t('action'), danger: !plan }))) return;
      ready = false;
      upload = { name: file.name, size: file.size, sent: 0 };
      await sendSavegame(stack.id, file, signal, (sent) => upload && (upload.sent = sent));
      await startJob(ok(api.POST('/stacks/{id}/savegame', { params: { path: { id: stack.id } } })), { log: true });
    } catch (error) {
      if (!signal.aborted) problem = errorText(error) ?? '';
    } finally {
      upload = undefined;
    }
  }
</script>

<Section title={t('title')} text={savegame.help}>
  <div class="grid justify-items-start gap-3 p-4 text-[13px]">
    {#if problem}<Notice type="error">{problem}</Notice>{/if}
    {#if upload}
      <div class="w-full max-w-md">
        <p class="break-all" role="status">{t('sending', { name: upload.name })}</p>
        <progress class="meter mt-1 w-full" aria-label={t('sending', { name: upload.name })} value={upload.sent} max={upload.size}></progress>
        <p class="text-xs text-muted">{t('of', { sent: bytes(upload.sent), size: bytes(upload.size) })}</p>
      </div>
      <button type="button" class="btn btn-sm" onclick={() => abort?.abort()}>{t('cancel')}</button>
    {:else if stack.state === 'active'}
      <label class="btn btn-sm focus-within:outline-2 focus-within:outline-offset-2 focus-within:outline-focus">{t('choose')}<input type="file" class="sr-only" accept={savegame.extensions.join(',')} onchange={choose} /></label>
      {#if copying}<p role="status">{t('copying')}</p>
      {:else}
        {#if allowed('packSavegame')}<button type="button" class="btn btn-sm" onclick={copy}>{t('download')}</button>{/if}
        {#if ready}<a class="link" href={url} download bind:this={link}>{t('again')}</a>{/if}
      {/if}
    {:else}<p class="text-muted">{t('start')}</p>{/if}
  </div>
</Section>
