<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import CopyButton from '#lib/ui/CopyButton.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { cloneCommand, configCommand } from './keys.ts';
  import type { Workspace } from './queries.ts';

  const t = messages('coding.keys', {
    title: 'Deploy keys', intro: 'A key lets Git in this workspace reach one repository. Add it there under Settings, Deploy keys, on GitHub, or the like elsewhere. Every agent of the workspace can use it.',
    name: 'Project', help: 'For example the name of the repository.', bad: 'Use 1 to 40 letters, digits, - and _, starting with a letter or digit.', create: 'Create key', close: 'Close',
    public: 'Public key', clone: 'Clone in a shell', existing: 'For a project that is there already, in its folder', copy: 'Copy: {what} of {name}', remove: 'Delete key {name}', removeTitle: 'Delete the key {name}?', removeText: 'Git can no longer reach the repository with it. Remove it from the repository as well.', removeAction: 'Delete key',
  });
  let { workspace, onclose }: { workspace: Workspace; onclose: () => void } = $props();
  const params = $derived({ path: { id: workspace.id } });
  const query = createQuery(() => ({ queryKey: ['project-keys', workspace.id], queryFn: () => ok(api.GET('/coding/workspaces/{id}/keys', { params })) }));
  let name = $state('');
  /** The new one is open, so that its key can be copied at once. */
  let made = $state<string>();
  const form = new Form(async () => {
    if (!form.check({ name: !/^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$/.test(name) && t('bad') })) return;
    made = (await ok(api.POST('/coding/workspaces/{id}/keys', { params, body: { name } }))).name;
    name = '';
    await query.refetch();
  }, ['name']);
  async function remove(key: string) {
    if (!(await confirmAction({ title: t('removeTitle', { name: key }), body: t('removeText'), action: t('removeAction'), danger: true }))) return;
    await attempt(async () => {
      await ok(api.DELETE('/coding/workspaces/{id}/keys/{name}', { params: { path: { id: workspace.id, name: key } } }));
      await query.refetch();
    });
  }
</script>

{#snippet line(what: string, key: string, value: string)}
  <div class="grid gap-1">
    <span class="text-xs text-muted">{what}</span>
    <div class="flex items-center gap-1 rounded-md border border-border bg-surface-2 ps-3 pe-1"><code class="min-w-0 flex-1 py-1.5 text-xs break-all text-fg select-all">{value}</code><CopyButton {value} label={t('copy', { what, name: key })} /></div>
  </div>
{/snippet}

<Dialog title={t('title')} {onclose} onsubmit={form.submit} busy={form.busy}>
  <div class="grid gap-4">
    <p class="text-[13px] text-muted">{t('intro')}</p>
    {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
    <TextField label={t('name')} help={t('help')} bind:value={name} mono maxlength={40} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('name')} />
    <Load {query}>
      {#snippet children(keys)}
        {#each keys as key (key.name)}
          <details class="rounded-md border border-border" open={key.name === made}>
            <summary class="min-h-9 cursor-pointer px-3 py-2 text-[13px] font-medium break-all">{key.name}</summary>
            <div class="grid gap-3 border-t border-border p-3">
              {@render line(t('public'), key.name, key.public)}
              {@render line(t('clone'), key.name, cloneCommand(key.name))}
              {@render line(t('existing'), key.name, configCommand(key.name))}
              <button type="button" class="btn btn-sm justify-self-start" aria-label={t('remove', { name: key.name })} onclick={() => remove(key.name)}><Icon name="trash" />{t('removeAction')}</button>
            </div>
          </details>
        {/each}
      {/snippet}
    </Load>
  </div>
  {#snippet footer()}
    <button type="button" class="btn" onclick={onclose}>{t('close')}</button>
    <SubmitButton label={t('create')} busy={form.busy} />
  {/snippet}
</Dialog>
