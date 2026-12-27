<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { date } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import CopyButton from '#lib/ui/CopyButton.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Section from '#lib/ui/Section.svelte';
  import State from '#lib/ui/State.svelte';
  import { refreshSite, run } from './actions.ts';

  const t = messages('sites.previews', {
    title: 'Previews', text: 'Branches with a site of their own', auto: 'Every pushed branch, below {domain}', manual: 'Only by hand, below {domain}', settings: 'Settings', setUp: 'Set up previews', deploy: 'Deploy a branch',
    off: 'Try a branch before it goes online', offText: 'Each branch gets a site of its own with a password, and is deleted some days after the last push.', none: 'No previews yet', noneText: 'Push a branch or deploy one by hand.',
    deletes: 'Deletes on {date}', user: 'User “preview”, password', show: 'Show the password of {branch}', copy: 'Copy the password of {branch}', newTab: '(opens in a new tab)', manage: 'Site of {branch}', remove: 'Delete the preview of {branch}',
    removeTitle: 'Delete the preview of “{branch}”?', removeBody: '{domain} goes offline and moves to the trash. After 7 days its files and databases are deleted for good. The branch in the repository stays.', removeAction: 'Delete preview',
  });
  type Preview = Schemas['Preview'];
  let { id, git }: { id: number; git: Schemas['GitDeploy'] } = $props();
  const domain = $derived(git.previews?.domain ?? '');
  const query = createQuery(() => ({ queryKey: keys.sites.sub(id, 'previews'), queryFn: () => ok(api.GET('/sites/{site_id}/previews', { params: { path: { site_id: id } } })), enabled: domain !== '' }));
  let dialog = $state<'settings' | 'branch'>();
  const close = () => (dialog = undefined);
  let shown = $state<number>();

  async function remove({ site_id, branch, domain }: Preview) {
    if (!(await confirmAction({ title: t('removeTitle', { branch }), body: t('removeBody', { domain }), action: t('removeAction'), danger: true }))) return;
    if (await run(ok(api.DELETE('/sites/{site_id}', { params: { path: { site_id } } })))) await refreshSite(id);
  }
</script>

<Section title={t('title')} text={!domain ? t('text') : t(git.previews?.enabled ? 'auto' : 'manual', { domain })}>
  {#snippet actions()}
    {#if domain && allowed('createPreview')}
      <button type="button" class="btn btn-sm" onclick={() => (dialog = 'settings')}><Icon name="sliders" />{t('settings')}</button>
      <button type="button" class="btn btn-sm" onclick={() => (dialog = 'branch')}><Icon name="git-branch" />{t('deploy')}</button>
    {/if}
  {/snippet}
  {#if !domain}
    <EmptyState icon="git-branch" title={t('off')} text={t('offText')} heading="h3"><button type="button" class="btn" onclick={() => (dialog = 'settings')}>{t('setUp')}</button></EmptyState>
  {:else}
    <Load {query} rows={3}>
      {#snippet children(previews)}
        {#if !previews.length}<EmptyState icon="git-branch" title={t('none')} text={t('noneText')} heading="h3" />{/if}
        <ul class="divide-y divide-border">
          {#each previews as preview (preview.site_id)}
            {const { branch, password } = $derived(preview)}
            <li class="flex flex-wrap items-center gap-x-4 gap-y-1.5 px-4 py-2 text-[13px]">
              <div class="min-w-0 basis-full sm:flex-1 sm:basis-56">
                <p class="flex flex-wrap items-center gap-x-2"><a class="link inline-flex min-h-7 items-center font-mono font-medium break-all" href="/sites/{preview.site_id}" aria-label={t('manage', { branch })}>{branch}</a><State state={preview.state} /></p>
                <a class="link inline-block py-1 text-xs break-all" href="{preview.https === false ? 'http' : 'https'}://{preview.domain}/" target="_blank" rel="noopener noreferrer">{preview.domain} <span class="sr-only">{t('newTab')}</span></a>
              </div>
              {#if password}
                <div>
                  <p class="text-xs text-muted">{t('user')}</p>
                  <p class="flex items-center font-mono text-xs"><span class="min-w-24 break-all">{shown === preview.site_id ? password : '••••••••••'}</span>
                    <button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('show', { branch })} title={t('show', { branch })} aria-pressed={shown === preview.site_id} onclick={() => (shown = shown === preview.site_id ? undefined : preview.site_id)}><Icon name={shown === preview.site_id ? 'eye-off' : 'eye'} /></button>
                    <CopyButton value={password} label={t('copy', { branch })} /></p>
                </div>
              {/if}
              {#if preview.deleted_at}<p class="text-xs text-muted flex-1 text-end sm:w-40 sm:flex-none">{t('deletes', { date: date(preview.deleted_at) })}</p>{/if}
              {#if allowed('trashSite')}<button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('remove', { branch })} title={t('remove', { branch })} onclick={() => remove(preview)}><Icon name="trash" /></button>{/if}
            </li>
          {/each}
        </ul>
      {/snippet}
    </Load>
  {/if}
</Section>
{#if dialog === 'settings'}{#await import('./PreviewSettingsDialog.svelte') then { default: PreviewSettingsDialog }}<PreviewSettingsDialog {git} onclose={close} />{/await}
{:else if dialog === 'branch'}{#await import('./PreviewBranchDialog.svelte') then { default: PreviewBranchDialog }}<PreviewBranchDialog {id} onclose={close} />{/await}{/if}
