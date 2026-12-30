<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { maskEmails } from '#lib/mask.ts';
  import { queryClient } from '#lib/query.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import ErrorState from '#lib/ui/ErrorState.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextArea from '#lib/ui/TextArea.svelte';
  import { gitStatusOptions, repositoriesOptions, type Workspace } from '../queries.ts';
  import { unpushed } from '../review.ts';
  import { refreshBoard } from './actions.ts';
  import { repositoryAt, type Card } from './board.ts';
  import Proposal from './Proposal.svelte';

  const t = messages('coding.board.finish', {
    title: 'Finish the task', sleeps: 'First its console goes to sleep, so that nothing changes any more. Then the folder is free for the next task.', free: 'The folder is free for the next task then.', changed: '1 file has changed.|{count} files have changed.', many: 'Many files have changed.', into: 'All of it goes into one commit on the branch {branch} and is pushed.', ahead: 'The branch {branch} has commits that aren’t pushed yet.', clean: 'Everything is committed and pushed.', noGit: 'The folder “{folder}” is no Git project, so there is nothing to commit.',
    whole: 'The commit takes the whole project “{repository}”, not only the folder “{folder}”.', wholeWorkspace: 'The commit takes the whole workspace, not only the folder “{folder}”.', newer: 'The files or the branch have changed meanwhile. Look at it again before you go on.',
    message: 'What changed', noMessage: 'Say in a few words what changed.', commit: 'Commit, push and finish', push: 'Push and finish', only: 'Finish without pushing', finish: 'Finish', cancel: 'Cancel', close: 'Close',
    done: 'Finished. The console sleeps, and the folder is free.',
  });
  let { card, workspace, connected, onclose }: { card: Card; workspace: Workspace; /** There is a repository that a pull request could go to. */ connected: boolean; onclose: () => void } = $props();
  const projects = createQuery(() => repositoriesOptions(workspace.id));
  const repository = $derived(repositoryAt(card.folder, projects.data ?? []));
  const awake = $derived(workspace.consoles.some(({ id, awake }) => id === card.console_id && awake));
  const status = createQuery(() => ({ ...gitStatusOptions(workspace.id, repository!), staleTime: 0, enabled: repository !== undefined }));
  const git = $derived(repository === undefined ? undefined : status.data);
  type Git = NonNullable<typeof git>;
  const stepOf = (now: Git | undefined) => (now && (now.changes.length > 0 || now.more) ? 'commit' : now && unpushed(now) ? 'push' : 'finish');
  const step = $derived(stepOf(git));
  const failed = $derived(projects.isError ? projects : status.isError && !git ? status : undefined);
  const known = $derived(projects.data !== undefined && (repository === undefined || (git !== undefined && !status.isFetching)));
  // The dialog lives as long as its question.
  // svelte-ignore state_referenced_locally
  let message = $state(card.title);
  let done = $state(false);

  async function finish() {
    await ok(api.POST('/coding/cards/{id}/finish', { params: { path: { id: card.id } } }));
    await refreshBoard();
    done = true;
  }
  const params = $derived({ path: { id: workspace.id } });
  const form = new Form(async () => {
    if (!known || !form.check({ message: step === 'commit' && !message.trim() && t('noMessage') })) return;
    if (git && repository !== undefined) {
      const [seen, folder] = [git, repository];
      // An agent that still works would write into the commit.
      if (awake) {
        await ok(api.POST('/coding/consoles/{id}/sleep', { params: { path: { id: card.console_id } } }));
        await refreshBoard();
      }
      const now = await queryClient.fetchQuery({ ...gitStatusOptions(workspace.id, folder), staleTime: 0 });
      const next = stepOf(now);
      if (now.branch !== seen.branch || (next !== 'finish' && next !== stepOf(seen))) return void (form.message = t('newer'));
      try {
        if (next === 'commit') await ok(api.POST('/coding/workspaces/{id}/git/commit', { params, body: { folder, message: message.trim() } }));
        if (next !== 'finish') await ok(api.POST('/coding/workspaces/{id}/git/sync', { params, body: { folder, push: true } }));
      } finally {
        await queryClient.invalidateQueries({ queryKey: keys.workspaceGit(workspace.id) }); // a second try goes on where this one stopped
      }
    }
    await finish();
  }, ['message']);
  /** Leaves the files as they are. */
  const only = new Form(finish);
  const busy = $derived(form.busy || only.busy);
  const problem = $derived(form.message ?? only.message);
</script>

<Dialog title={t('title')} {onclose} onsubmit={form.submit} {busy}>
  <div class="grid gap-4">
    {#if problem}<Notice type="error">{problem}</Notice>{/if}
    <p class="font-semibold [overflow-wrap:anywhere]">{maskEmails(card.title)}</p>
    {#if done}
      <div role="status"><Notice type="success">{t('done')}</Notice></div>
      {#if connected}<Proposal card={card.id} />{/if}
    {:else}
      {#if failed}<ErrorState error={failed.error} retry={() => failed.refetch()} />
      {:else if projects.data && repository === undefined}<p class="text-[13px]">{t('noGit', { folder: card.folder })}</p>
      {:else if !git}<Skeleton rows={2} />
      {:else if step === 'commit'}
        <p class="text-[13px]">{git.more ? t('many') : t('changed', { count: git.changes.length })} {t('into', { branch: git.branch })}</p>
        {#if repository !== card.folder}<p class="text-[13px] [overflow-wrap:anywhere]">{repository === '.' ? t('wholeWorkspace', { folder: card.folder }) : t('whole', { repository: repository!, folder: card.folder })}</p>{/if}
        <TextArea label={t('message')} bind:value={message} maxlength={5000} required error={form.field('message')} />
      {:else}<p class="text-[13px]">{step === 'push' ? t('ahead', { branch: git.branch }) : t('clean')}</p>{/if}
      <p class="text-[13px] text-muted">{t(awake ? 'sleeps' : 'free')}</p>
    {/if}
  </div>
  {#snippet footer()}
    {#if done}<button type="button" class="btn btn-primary" onclick={onclose} {@attach (node) => node.focus()}>{t('close')}</button>
    {:else}
      <button type="button" class="btn" disabled={busy} onclick={onclose}>{t('cancel')}</button>
      {#if step !== 'finish' || failed}<button type="button" class="btn" aria-busy={only.busy} disabled={form.busy} onclick={() => only.submit()}>{t('only')}</button>{/if}
      {#if !failed}<SubmitButton label={t(step)} busy={form.busy} disabled={!known || only.busy} />{/if}
    {/if}
  {/snippet}
</Dialog>
