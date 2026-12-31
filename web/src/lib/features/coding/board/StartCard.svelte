<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ApiError, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { Form } from '#lib/form.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import { maskEmails } from '#lib/mask.ts';
  import { queryClient } from '#lib/query.ts';
  import Checkbox from '#lib/ui/Checkbox.svelte';
  import Dialog from '#lib/ui/Dialog.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Notice from '#lib/ui/Notice.svelte';
  import SubmitButton from '#lib/ui/SubmitButton.svelte';
  import TextField from '#lib/ui/TextField.svelte';
  import { awake, cardOptions, consoleName, isReady, repositoriesOptions, toolName, type Coding, type Workspace } from '../queries.ts';
  import { refreshBoard, removeCard, sleepConsole } from './actions.ts';
  import { agentsIn, branchFor, holderOf, httpsLink, isTrello, issueNumber, type Card } from './board.ts';
  import TaskText from './TaskText.svelte';

  const t = messages('coding.board.start', {
    task: 'This is what the agent gets', foreign: 'Somebody else wrote this text.', foreignAny: 'It comes from an issue or a Trello card, and the agent takes it for your task. Read all of it before you start.', issue: 'Open issue {number}', trello: 'Open the card on Trello', newTab: '(opens in a new tab)',
    hiddenAny: 'The text has parts that its own page doesn’t show. You see them here: look for orders that don’t belong to the task.', cutAny: 'The text was too long, so its end is missing here and for the agent.',
    pi: 'Pi runs every command without asking. If this text tells it to do harm, nobody stops it.',
    where: '{agent} begins a new conversation in the folder “{folder}”.', whereAll: '{agent} begins a new conversation in the folder of all projects.', point: 'Its console makes a restore point at the start, if the folder is a Git project and quick to read.',
    held: 'The task “{title}” has this folder until it is finished or put back.', busy: 'An agent is awake in this folder already, and two would change the same files.', heldBranch: 'With a branch of its own, this one can start now.',
    full: '{count} consoles are awake, the most for the memory of this server. Put one to sleep first.', sleep: 'Put to sleep', sleepName: 'Put to sleep: {name}',
    own: 'Work on a branch of its own', ownHelp: 'In a new folder next to “{folder}”, so nothing else is touched. A pull request needs such a branch, too.', branch: 'Name of the branch', noBranch: 'Enter a name for the branch.',
    missing: '{name} isn’t installed.', install: 'Install it', changed: 'The task has changed meanwhile. Read it again before you start it.', gone: 'This task has started already.',
    start: 'Start {agent}', edit: 'Change', remove: 'Delete', cancel: 'Cancel',
  });
  /** Agents that don't ask before a command. */
  const UNASKED = ['pi'];
  type Props = { id: number; title: string; workspace: Workspace; coding: Coding; cards: Card[]; onedit: (seen: Schemas['BoardCardText']) => void; onstarted: (console: number) => unknown; onclose: () => void };
  let { id, title, workspace, coding, cards, onedit, onstarted, onclose }: Props = $props();
  const params = $derived({ path: { id } });
  const detail = createQuery(() => cardOptions(id));
  const card = $derived(detail.data?.card);
  const agent = $derived(card ? toolName(coding.tools, card.tool) : '');
  const projects = createQuery(() => repositoriesOptions(workspace.id));

  const holder = $derived(card && holderOf(card.folder, cards));
  const agents = $derived(card ? agentsIn(card.folder, workspace.consoles) : []);
  const branchable = $derived(card !== undefined && card.folder !== '.' && projects.data?.includes(card.folder) === true);
  let wished = $state<boolean>();
  const own = $derived(branchable && (wished ?? (holder !== undefined || agents.length > 0)));
  let named = $state<string>();
  const branch = $derived(named ?? (card ? branchFor(card) : ''));
  /** Stays when a later step fails, so that a second try doesn't make another one. */
  let made: { branch: string; folder: string } | undefined;

  const everyone = $derived(awake(coding.workspaces));
  const full = $derived(everyone.length >= coding.max_awake);
  const inTheWay = $derived(full ? everyone : agents);
  const ready = $derived(coding.tools.some((tool) => tool.id === card?.tool && isReady(tool)));
  const blocked = $derived(!ready || full || (!own && (holder !== undefined || agents.length > 0)));

  /** Moves the task to a new branch. Returns its new version, if it still says what the person has read. */
  async function moveToBranch(seen: Schemas['BoardCardText']): Promise<number> {
    const name = branch.trim();
    if (made?.branch !== name) made = { branch: name, folder: (await ok(api.POST('/coding/workspaces/{id}/git/branch', { params: { path: { id: workspace.id } }, body: { folder: seen.card.folder, branch: name } }))).folder };
    const { folder } = made;
    const { version, title, tool } = seen.card;
    await ok(api.PUT('/coding/cards/{id}', { params, body: { version, title, text: seen.text, tool, folder } }));
    [wished, named, made] = [false, undefined, undefined];
    void queryClient.invalidateQueries({ queryKey: keys.workspaceGit(workspace.id, 'projects') });
    const now = await ok(api.GET('/coding/cards/{id}', { params }));
    if (now.task !== seen.task || now.card.tool !== tool || now.card.folder !== folder) throw new ApiError(409, 'changed', t('changed'));
    return now.card.version;
  }
  const form = new Form(async () => {
    const seen = detail.data;
    if (!seen || blocked || !form.check({ branch: own && !branch.trim() && t('noBranch') })) return;
    try {
      const version = own ? await moveToBranch(seen) : seen.card.version;
      const { console_id } = await ok(api.POST('/coding/cards/{id}/start', { params, body: { version } }));
      await refreshBoard();
      onstarted(console_id);
    } catch (error) {
      await Promise.all([detail.refetch(), refreshBoard()]); // what is shown next is what a second try starts
      throw error;
    }
  }, ['branch']);
  async function remove() {
    if (card && (await removeCard(card))) onclose();
  }
</script>

<Dialog title={maskEmails(title)} size="lg" {onclose} onsubmit={form.submit} busy={form.busy}>
  {#if form.message}<div class="mb-4" {@attach (node) => node.scrollIntoView({ block: 'nearest' })}><Notice type="error">{form.message}</Notice></div>{/if}
  <Load query={detail} rows={4}>
    {#snippet children({ card, task })}
      <div class="grid gap-4">
        {#if card.state !== 'todo'}<Notice type="info">{t('gone')}</Notice>{/if}
        {#if card.link}
          {const link = $derived(httpsLink(card.link))}
          <Notice type="warning">
            <p class="font-semibold">{t('foreign')}</p>
            <p>{t('foreignAny')} {#if link}<a class="link" href={link} target="_blank" rel="noopener noreferrer">{isTrello(link) ? t('trello') : t('issue', { number: `#${issueNumber(link)}` })} <span class="sr-only">{t('newTab')}</span></a>{/if}</p>
            {#if card.hidden || card.cut || UNASKED.includes(card.tool)}
              <ul class="mt-1.5 grid list-disc gap-1 ps-4">
                {#if card.hidden}<li class="font-semibold">{t('hiddenAny')}</li>{/if}
                {#if card.cut}<li>{t('cutAny')}</li>{/if}
                {#if UNASKED.includes(card.tool)}<li class="font-semibold">{t('pi')}</li>{/if}
              </ul>
            {/if}
          </Notice>
        {/if}
        <TaskText label={t('task')} text={task} />
        {#if card.state === 'todo'}
          <p class="text-[13px] text-muted">{card.folder === '.' ? t('whereAll', { agent }) : t('where', { agent, folder: card.folder })} {t('point')}</p>
          {#if !ready}<Notice type="warning">{t('missing', { name: agent })} <a class="link" href="/coding/settings">{t('install')}</a></Notice>
          {:else if holder || inTheWay.length}
            <Notice type={blocked ? 'warning' : 'info'}>
              {#if holder}<p>{t('held', { title: maskEmails(holder.title) })} {#if branchable}{t('heldBranch')}{/if}</p>{/if}
              {#if full}<p>{t('full', { count: everyone.length })}</p>{:else if !holder}<p>{t('busy')} {#if branchable}{t('heldBranch')}{/if}</p>{/if}
              {#if full || !holder}
                <ul class="mt-1 divide-y divide-border">
                  {#each inTheWay as console (console.id)}
                    {const name = $derived(consoleName(coding.tools, console))}
                    <li class="flex flex-wrap items-center gap-x-3 gap-y-1 py-1.5"><span class="min-w-0 flex-1 basis-32 [overflow-wrap:anywhere]">{name}</span><button type="button" class="btn btn-sm" aria-label={t('sleepName', { name })} onclick={() => sleepConsole(console.id)}><Icon name="moon" />{t('sleep')}</button></li>
                  {/each}
                </ul>
              {/if}
            </Notice>
          {/if}
          {#if branchable}
            <div class="grid gap-3">
              <Checkbox label={t('own')} help={t('ownHelp', { folder: card.folder })} bind:checked={() => own, (on) => (wished = on)} />
              {#if own}<TextField label={t('branch')} class="ms-6" bind:value={() => branch, (name) => (named = name)} mono maxlength={100} autocomplete="off" autocapitalize="off" spellcheck={false} required error={form.field('branch')} />{/if}
            </div>
          {/if}
        {/if}
      </div>
    {/snippet}
  </Load>
  {#snippet footer()}
    {#if detail.data && card?.state === 'todo'}
      {const seen = $derived(detail.data)}
      <div class="me-auto flex flex-wrap gap-2">
        <button type="button" class="btn" disabled={form.busy} onclick={remove}><Icon name="trash" />{t('remove')}</button>
        <button type="button" class="btn" disabled={form.busy} onclick={() => onedit(seen)}><Icon name="pencil" />{t('edit')}</button>
      </div>
    {/if}
    <button type="button" class="btn" disabled={form.busy} onclick={onclose}>{t('cancel')}</button>
    {#if card?.state === 'todo'}<SubmitButton label={t('start', { agent })} busy={form.busy} disabled={blocked || detail.isFetching} />{/if}
  {/snippet}
</Dialog>
