<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { page } from '$app/state';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { attempt } from '#lib/attempt.ts';
  import { confirmAction } from '#lib/confirm.svelte.ts';
  import { onEvent } from '#lib/events/index.svelte.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { isOver } from '#lib/jobs.svelte.ts';
  import { keys } from '#lib/keys.ts';
  import { queryClient } from '#lib/query.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import Select from '#lib/ui/Select.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextArea from '#lib/ui/TextArea.svelte';
  import ChangedFile from './ChangedFile.svelte';
  import NewBranch from './NewBranch.svelte';
  import RestorePoints from './RestorePoints.svelte';
  import Review from './Review.svelte';
  import { unpushed } from './review.ts';
  import { codingOptions, gitStatusOptions, repositoriesOptions } from './queries.ts';

  const t = messages('coding.changes', {
    coding: 'Agents', title: 'Git changes', consoles: 'Consoles', board: 'Board', project: 'Project', none: 'No project with Git', noneText: 'Clone one in the workspace, or start Git in a folder there.', refresh: 'Look again',
    branch: 'Branch {branch}', local: 'not pushed yet', ahead: '1 commit to push|{count} commits to push', behind: '1 commit to pull|{count} commits to pull', pull: 'Pull', parallel: 'Parallel branch', push: 'Push', clean: 'Nothing has changed since the last commit.',
    message: 'What changed', messageHelp: 'All files of the list go into the commit.', commit: 'Commit', more: 'There are more changes than this list shows. A commit takes them as well.', files: 'Changed files',
    discardTitle: 'Discard the changes in {path}?', discardText: 'The file goes back to the last commit. What changed since then is lost.', trashTitle: 'Discard {path}?', trashText: 'It is new, so it goes to the trash of the file manager.', discard: 'Discard',
  });
  let { id }: { id: number } = $props();
  const coding = createQuery(() => codingOptions());
  const workspace = $derived(coding.data?.workspaces.find((one) => one.id === id));
  const path = $derived({ id });
  const projects = createQuery(() => repositoriesOptions(id));
  /** A task of the board links to its folder. */
  let chosen = $state(page.url.searchParams.get('folder') ?? undefined);
  const folder = $derived(chosen !== undefined && projects.data?.includes(chosen) ? chosen : projects.data?.[0]);
  /** Stays with the project that was shown, also when the list gets longer. */
  $effect(() => {
    if (folder !== undefined && folder !== chosen) choose(folder);
  });
  function choose(project: string) {
    chosen = project;
    message = '';
  }
  const status = createQuery(() => ({ ...gitStatusOptions(id, folder!), enabled: folder !== undefined }));
  const again = () => queryClient.invalidateQueries({ queryKey: keys.workspaceGit(id) });
  $effect(() => onEvent('job', ({ data }) => {
    if (data.kind === 'coding.clone' && isOver(data.state)) void again();
  }));
  let message = $state('');
  let syncing = $state(false);
  let branching = $state(false);
  async function show(created: string) {
    await again();
    choose(created);
  }
  const form = new Form(async () => {
    await ok(api.POST('/coding/workspaces/{id}/git/commit', { params: { path }, body: { folder: folder!, message } }));
    message = '';
    await again();
  }, ['message']);

  async function sync(push: boolean) {
    syncing = true;
    await attempt(() => ok(api.POST('/coding/workspaces/{id}/git/sync', { params: { path }, body: { folder: folder!, push } })));
    await again();
    syncing = false;
  }
  async function discard({ path: file, kind }: Schemas['GitChange']) {
    const project = folder!;
    const fresh = kind === 'new' || kind === 'added';
    if (!(await confirmAction({ title: t(fresh ? 'trashTitle' : 'discardTitle', { path: file }), body: t(fresh ? 'trashText' : 'discardText'), action: t('discard'), danger: true }))) return;
    const full = [project, file.replace(/\/$/, '')].join('/');
    const cut = full.lastIndexOf('/');
    await attempt(async () => {
      if (kind !== 'new') await ok(api.POST('/coding/workspaces/{id}/git/discard', { params: { path }, body: { folder: project, path: file } }));
      if (!fresh) return;
      const { results } = await ok(api.POST('/coding/workspaces/{id}/files/remove', { params: { path }, body: { folder: full.slice(0, cut).replace(/^\.\//, ''), names: [full.slice(cut + 1)] } }));
      const problem = results.find(({ error }) => error)?.error;
      if (problem) throw new Error(problem);
    });
    await again();
  }
</script>

<PageHeader title={t('title')} parents={[{ label: t('coding'), href: '/coding' }, ...(workspace ? [{ label: workspace.name, href: `/coding/${id}` }] : [])]}>
  {#snippet actions()}
    <button type="button" class="btn btn-sm" onclick={again}><Icon name="refresh" />{t('refresh')}</button>
    {#if workspace?.board}<a class="btn btn-sm" href="/coding/{id}/board"><Icon name="layout-dashboard" />{t('board')}</a>{/if}
    <a class="btn btn-sm" href="/coding/{id}"><Icon name="terminal" />{t('consoles')}</a>
  {/snippet}
</PageHeader>
<Page>
  <Load query={projects}>
    {#snippet children(folders)}
      {#if !folders.length}<div class="card"><EmptyState icon="git-branch" title={t('none')} text={t('noneText')} /></div>
      {:else}
        {#if folders.length > 1}<Select label={t('project')} class="max-w-sm" bind:value={() => folder!, choose} options={folders.map((value) => ({ value, label: value }))} />{/if}
        <Load query={status}>
          {#snippet children(git)}
            <div class="flex flex-wrap items-center gap-2 text-[13px]">
              <p class="me-auto"><span class="font-medium">{t('branch', { branch: git.branch })}</span>
                <span class="text-muted">{[!git.upstream && t('local'), git.ahead && t('ahead', { count: git.ahead }), git.behind && t('behind', { count: git.behind })].filter(Boolean).join(', ')}</span></p>
              {#if folder !== '.' && !git.empty}<button type="button" class="btn btn-sm" onclick={() => (branching = true)}><Icon name="git-branch" />{t('parallel')}</button>{/if}
              {#if git.upstream}<button type="button" class="btn btn-sm" disabled={syncing} onclick={() => sync(false)}><Icon name="download" />{t('pull')}</button>{/if}
              <button type="button" class="btn btn-sm" disabled={syncing || git.empty || (!!git.upstream && !git.ahead)} onclick={() => sync(true)}><Icon name="upload" />{t('push')}</button>
            </div>
            {#key folder}<Review workspace={id} folder={folder!} checkable={unpushed(git)} primary={!git.changes.length && !git.more} />{/key}
            {#if git.changes.length || git.more}
              {#if git.changes.length}<ul class="card divide-y divide-border" aria-label={t('files')}>
                {#each git.changes as change (change.path)}<ChangedFile workspace={id} folder={folder!} {change} fresh={git.empty} ondiscard={() => discard(change)} />{/each}
              </ul>{/if}
              {#if git.more}<Notice type="warning">{t('more')}</Notice>{/if}
              <form class="grid gap-3" novalidate onsubmit={form.submit}>
                {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
                <TextArea label={t('message')} help={t('messageHelp')} bind:value={message} maxlength={5000} required error={form.field('message')} />
                <div><SubmitButton label={t('commit')} busy={form.busy} /></div>
              </form>
            {:else}<p class="text-[13px] text-muted">{t('clean')}</p>{/if}
          {/snippet}
        </Load>
        <RestorePoints workspace={id} folder={folder!} onrestored={again} />
      {/if}
    {/snippet}
  </Load>
</Page>
{#if branching && folder}<NewBranch workspace={id} {folder} oncreated={show} onclose={() => (branching = false)} />{/if}
