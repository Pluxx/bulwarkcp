<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { maskEmails } from '#lib/mask.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import TextArea from '#lib/ui/TextArea.svelte';
  import ConsoleScreen from '../ConsoleScreen.svelte';
  import { cardOptions, gitStatusOptions, repositoriesOptions, reviewerOptions, type Tool, type Workspace } from '../queries.ts';
  import Review from '../Review.svelte';
  import { unpushed } from '../review.ts';
  import { putBack, refreshBoard, removeCard, sleepConsole } from './actions.ts';
  import { repositoryAt, type Card, type Place } from './board.ts';
  import CardSource from './CardSource.svelte';
  import CardState from './CardState.svelte';
  import Proposal from './Proposal.svelte';
  import TaskText from './TaskText.svelte';

  const t = messages('coding.board.card', {
    task: 'Task', screen: 'What its console shows', answer: 'Answer to the agent', noAnswer: 'Enter an answer.', send: 'Send answer', sent: 'Sent. The agent goes on.',
    quiet: 'The agent has stopped working. Look at what it did: it may be finished, or stuck.', ended: 'Nothing runs any more. Open the console to go on with the conversation, look at the changes, or put the task back.', gone: 'Its console was deleted. Look at the changes, or put the task back.',
    files: '1 file has changed.|{count} files have changed.', none: 'No files have changed since the last commit.', changes: 'Show changes', console: 'Open console', sleep: 'Put to sleep', back: 'Put back', remove: 'Delete', finish: 'Finish…', close: 'Close',
  });
  type Props = { card: Card; place: Place; workspace: Workspace; tools: Tool[]; /** There is a repository that a pull request could go to. */ connected: boolean; onfinish: () => void; onclose: () => void };
  let { card, place, workspace, tools, connected, onfinish, onclose }: Props = $props();
  const detail = createQuery(() => cardOptions(card.id));
  const console = $derived(card.state === 'started' ? workspace.consoles.find(({ id }) => id === card.console_id) : undefined);
  const waits = $derived(place.column === 'waiting');

  /** A picture once, not every few seconds: the console itself is one click away. */
  const screens = createQuery(() => ({ queryKey: ['console-screens'], queryFn: () => ok(api.GET('/coding/screens')), enabled: console?.awake === true, staleTime: 0 }));
  const screen = $derived(screens.data?.find(({ id }) => id === console?.id)?.text);

  const projects = createQuery(() => ({ ...repositoriesOptions(workspace.id), enabled: card.state === 'started' }));
  const repository = $derived(card.state === 'started' ? repositoryAt(card.folder, projects.data ?? []) : undefined);
  const status = createQuery(() => ({ ...gitStatusOptions(workspace.id, repository!), staleTime: 0, enabled: repository !== undefined }));
  const reviewer = createQuery(() => ({ ...reviewerOptions(workspace.id), enabled: waits && repository !== undefined }));

  let answer = $state('');
  const form = new Form(async () => {
    if (!form.check({ text: !answer.trim() && t('noAnswer') })) return;
    await ok(api.POST('/coding/consoles/{id}/text', { params: { path: { id: card.console_id } }, body: { text: answer.trim() } }));
    await refreshBoard();
    toast(t('sent'), { type: 'success' });
    onclose();
  }, ['text']);
  const closing = (work: (card: Card) => Promise<boolean>) => async () => void ((await work(card)) && onclose());
</script>

<Dialog title={maskEmails(card.title)} size="lg" {onclose} busy={form.busy}>
  <div class="grid gap-4">
    <div class="flex flex-wrap items-center gap-x-3 gap-y-1"><CardState {card} {place} /><CardSource {card} {tools} linked /></div>
    {#if place.reason === 'quiet'}<p class="text-[13px]">{t('quiet')}</p>
    {:else if place.reason === 'ended'}<p class="text-[13px]">{t(console ? 'ended' : 'gone')}</p>{/if}

    {#if console?.awake && screen}
      <figure class="grid gap-1"><figcaption class="text-[13px] font-semibold">{t('screen')}</figcaption><ConsoleScreen text={screen} /></figure>
    {/if}
    {#if waits && console?.replies}
      <form class="grid gap-2" novalidate onsubmit={form.submit}>
        {#if form.message}<Notice type="error">{form.message}</Notice>{/if}
        <TextArea label={t('answer')} rows={3} maxlength={5000} required bind:value={answer} error={form.field('text')} />
        <button type="submit" class="btn btn-sm justify-self-end" aria-busy={form.busy}><Icon name={form.busy ? 'loader' : 'send'} class={form.busy ? 'spin' : ''} />{t('send')}</button>
      </form>
    {/if}

    {#if card.state === 'started'}
      <div class="flex flex-wrap items-center gap-2 text-[13px]">
        {#if status.data}<p class="me-auto">{status.data.changes.length ? t('files', { count: status.data.changes.length }) : t('none')}</p>{/if}
        {#if repository}<a class="btn btn-sm" href="/coding/{workspace.id}/changes?{new URLSearchParams({ folder: repository })}"><Icon name="git-branch" />{t('changes')}</a>{/if}
        {#if console}<a class="btn btn-sm" href="/coding/{workspace.id}?console={console.id}"><Icon name="terminal" />{t('console')}</a>{/if}
        {#if console?.awake}<button type="button" class="btn btn-sm" onclick={() => sleepConsole(console.id)}><Icon name="moon" />{t('sleep')}</button>{/if}
      </div>
    {/if}
    {#if waits && repository && reviewer.data?.enabled && status.data}<Review workspace={workspace.id} folder={repository} checkable={unpushed(status.data)} primary={false} />{/if}
    {#if card.state === 'done' && connected}<Proposal card={card.id} />{/if}
    <Load query={detail} rows={3}>{#snippet children({ text })}<TaskText label={t('task')} {text} />{/snippet}</Load>
  </div>
  {#snippet footer()}
    <div class="me-auto flex flex-wrap gap-2">
      {#if card.state === 'done'}<button type="button" class="btn" onclick={closing(removeCard)}><Icon name="trash" />{t('remove')}</button>{/if}
      <button type="button" class="btn" onclick={closing(putBack)}><Icon name="rotate-ccw" />{t('back')}</button>
    </div>
    <button type="button" class="btn" onclick={onclose}>{t('close')}</button>
    {#if waits}<button type="button" class="btn btn-primary" onclick={onfinish}>{t('finish')}</button>{/if}
  {/snippet}
</Dialog>
