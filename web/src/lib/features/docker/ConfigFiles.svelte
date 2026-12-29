<script lang="ts">
  import { api, ApiError, CancelledError, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { languageOf } from '#lib/features/sites/files/paths.ts';
  import { guardLeave } from '#lib/features/sites/leave.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { startJob } from '#lib/jobs.svelte.ts';
  import { errorText, toast } from '#lib/toast.svelte.ts';
  import CodeEditor from '#lib/ui/CodeEditor.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Section from '#lib/ui/Section.svelte';
  import type { Stack } from './stack.ts';

  const t = messages('docker.configs', {
    title: 'Settings files', text: 'The app’s own files, for everything that the form under Settings doesn’t have. They can contain passwords.', files: 'Files', label: 'Content of {name}', missing: 'The app has not made this file yet. Some files appear only after the first start or with certain settings.', save: 'Save', restart: 'Save and restart', saved: 'Saved. The app reads the file at its next start.', effect: 'Most apps read their files only when they start.',
    changed: 'The file was changed on the server while you were editing. Load it again to see the new version. Your changes are lost then.', reload: 'Load it again', leave: 'Your changes to {name} are not saved and would be lost.', leaveTitle: 'Leave without saving?', leaveAction: 'Leave',
  });
  let { stack, configs }: { stack: Stack; configs: Schemas['RecipeConfig'][] } = $props();
  const params = $derived({ path: { id: stack.id } });
  let path = $state('');
  let text = $state.raw('');
  let stored = $state.raw('');
  let etag = '';
  let problem = $state('');
  let conflict = $state(false);
  let busy = $state(false);
  const dirty = $derived(path !== '' && text !== stored);
  guardLeave(() => (dirty ? t('leave', { name: path }) : undefined));

  async function open(name: string, again = false) {
    if (busy || (name === path && !again)) return;
    if (dirty && !again && !(await confirmAction({ title: t('leaveTitle'), body: t('leave', { name: path }), action: t('leaveAction'), danger: true }))) return;
    busy = true;
    problem = '';
    conflict = false;
    try {
      const file = await ok(api.POST('/stacks/{id}/config-file', { params, body: { path: name } }));
      [path, text, stored, etag] = [name, file.text, file.text, file.etag];
    } catch (error) {
      path = text = stored = '';
      if (!(error instanceof CancelledError)) problem = error instanceof ApiError && error.status === 404 ? t('missing') : (errorText(error) ?? '');
    }
    busy = false;
  }

  async function save(restart: boolean) {
    if (busy || conflict || !path) return;
    busy = true;
    problem = '';
    const sent = text;
    try {
      if (sent !== stored) {
        ({ etag } = await ok(api.PUT('/stacks/{id}/config-file', { params, body: { path, text: sent, etag } })));
        stored = sent;
        if (!restart) toast(t('saved'), { type: 'success' });
      }
      if (restart) await attempt(() => startJob(ok(api.POST('/stacks/{id}/action', { params, body: { action: 'restart' } })), { log: true }));
    } catch (error) {
      if (error instanceof ApiError && error.status === 409) conflict = true;
      else if (!(error instanceof CancelledError)) problem = errorText(error) ?? '';
    }
    busy = false;
  }
</script>

<Section title={t('title')} text={t('text')}>
  <div class="grid gap-4 p-4 lg:grid-cols-[18rem_1fr]">
    <ul class="grid content-start gap-1" aria-label={t('files')}>
      {#each configs as file (file.path)}
        <li><button type="button" class="w-full rounded-md px-2 py-1.5 text-start text-[13px] hover:bg-surface-2 {file.path === path ? 'bg-surface-2' : ''}" aria-current={file.path === path ? 'true' : undefined} onclick={() => open(file.path)}><span class="block font-mono text-xs break-all">{file.path}</span>{#if file.help}<span class="block text-xs text-muted">{file.help}</span>{/if}</button></li>
      {/each}
    </ul>
    <div class="grid min-w-0 content-start gap-3">
      {#if problem}<Notice type="error">{problem}</Notice>{/if}
      {#if conflict}<Notice type="warning">{t('changed')} <button type="button" class="link" onclick={() => open(path, true)}>{t('reload')}</button></Notice>{/if}
      {#if path}
        {#key path}<CodeEditor label={t('label', { name: path })} bind:value={text} language={languageOf(path)} class="h-[28rem]" onsave={() => void save(false)} />{/key}
        <div class="flex flex-wrap items-center justify-end gap-2">
          <p class="min-w-0 flex-1 basis-60 text-xs text-muted">{t('effect')}</p>
          <button type="button" class="btn btn-sm" disabled={busy || conflict || !dirty} onclick={() => save(false)}>{t('save')}</button>
          {#if stack.state === 'active'}<button type="button" class="btn btn-sm btn-primary" disabled={busy || conflict} onclick={() => save(true)}><Icon name="refresh" />{t('restart')}</button>{/if}
        </div>
      {/if}
    </div>
  </div>
</Section>
