<script lang="ts">
  import { tick } from 'svelte';
  import { createQuery } from '@tanstack/svelte-query';
  import { goto, replaceState } from '$app/navigation';
  import { page } from '$app/state';
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { toast } from '#lib/toast.svelte.ts';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Page from '#lib/ui/Page.svelte';
  import PageHeader from '#lib/ui/PageHeader.svelte';
  import { boardOptions, codingOptions } from '../queries.ts';
  import { COLUMNS, columnsOf, fetchLabel, hasRepository, placeOf, type Placed } from './board.ts';
  import BoardColumn from './BoardColumn.svelte';
  import CardDialog from './CardDialog.svelte';
  import CardForm from './CardForm.svelte';
  import FinishCard from './FinishCard.svelte';
  import Issues from './Issues.svelte';
  import SourceForm from './SourceForm.svelte';
  import StartCard from './StartCard.svelte';

  const t = messages('coding.board', {
    coding: 'Agents', title: 'Board', consoles: 'Consoles', changes: 'Git changes', add: 'New task', gone: 'This workspace doesn’t exist, or it isn’t ready yet.',
    off: 'The board is switched off', offText: 'It shows what agents work on and what waits for you. Its tasks are kept while it is off.', settings: 'Workspace settings',
    none: 'No task yet', noneTextAll: 'Write down what an agent should do, or get tasks from GitHub, GitLab or Trello. Nothing starts until you start it, and you see here what waits for you.',
    waiting: '1 task waits for you|{count} tasks wait for you', started: 'Started. The task comes back to you when the agent asks or stops.', console: 'Open console',
  });
  let { id }: { id: number } = $props();
  const coding = createQuery(() => codingOptions());
  const workspace = $derived(coding.data?.workspaces.find((one) => one.id === id && one.state === 'ready'));
  const board = createQuery(() => ({ ...boardOptions(id), enabled: workspace?.board === true }));
  const cards = $derived(board.data?.cards ?? []);
  const sources = $derived(board.data?.sources ?? []);
  const columns = $derived(columnsOf(cards, workspace?.consoles ?? []));
  const waiting = $derived(columns.waiting.length);

  type Open = { kind: 'new' | 'issues' | 'connect' } | { kind: 'start' | 'look' | 'finish'; card: Schemas['BoardCard'] } | { kind: 'edit'; seen: Schemas['BoardCardText'] };
  /** Decided when it opens, so that a dialog never turns into another one while somebody reads. */
  let open = $state.raw<Open>();
  const openCard = ({ card }: Placed) => (open = { kind: card.state === 'todo' ? 'start' : 'look', card });
  /** The studio leads to a task with "?task=". It opens once, and then the address is that of the board again. */
  let followed = false;
  $effect(() => {
    if (followed || !board.data || board.isFetching || !workspace) return;
    followed = true;
    const url = new URL(location.href);
    const card = cards.find(({ id }) => String(id) === url.searchParams.get('task'));
    if (!url.searchParams.has('task')) return;
    url.searchParams.delete('task');
    replaceState(url, page.state);
    if (card) openCard({ card, place: placeOf(card, workspace.consoles) });
  });
  /** The newest of an open one; undefined when it was deleted meanwhile. */
  const looked = $derived(open?.kind === 'look' ? cards.find((card) => open?.kind === 'look' && card.id === open.card.id) : undefined);

  /** The button that opened a dialog is gone once its task stands in another column. */
  async function close(task?: number, written = false) {
    open = undefined;
    await tick();
    if (!written && document.activeElement && document.activeElement !== document.body) return;
    (document.getElementById(`task-${task}`) ?? document.getElementById('board-todo') ?? document.getElementById('board-add'))?.focus();
  }
  async function started(card: number, console: number) {
    await close(card);
    toast(t('started'), { type: 'success', fades: true, action: { label: t('console'), run: () => void goto(`/coding/${id}?console=${console}`) } });
  }
</script>

{#snippet buttons()}
  <button type="button" class="btn btn-sm" onclick={() => (open = { kind: sources.length ? 'issues' : 'connect' })}><Icon name="download" />{fetchLabel(sources)}</button>
{/snippet}

<PageHeader title={t('title')} note={waiting ? t('waiting', { count: waiting }) : ''} parents={[{ label: t('coding'), href: '/coding' }, ...(workspace ? [{ label: workspace.name, href: `/coding/${id}` }] : [])]}>
  {#snippet actions()}
    {#if workspace}
      <a class="btn btn-sm" href="/coding/{id}"><Icon name="terminal" />{t('consoles')}</a>
      <a class="btn btn-sm" href="/coding/{id}/changes"><Icon name="git-branch" />{t('changes')}</a>
      {#if board.data && workspace.board}
        {@render buttons()}
        <button type="button" id="board-add" class="btn btn-sm btn-primary" onclick={() => (open = { kind: 'new' })}><Icon name="plus" />{t('add')}</button>
      {/if}
    {/if}
  {/snippet}
</PageHeader>
<Page>
  <Load query={coding}>
    {#snippet children({ tools })}
      {#if !workspace}<p class="text-[13px] text-muted">{t('gone')}</p>
      {:else if !workspace.board}
        <div class="card"><EmptyState icon="layout-dashboard" title={t('off')} text={t('offText')}><a class="btn btn-sm" href="/coding/{id}/settings">{t('settings')}</a></EmptyState></div>
      {:else}
        <Load query={board}>
          {#snippet children()}
            <!-- On a phone the columns stand below each other, and what waits is the third. -->
            <p class="text-[13px] {waiting ? 'xl:sr-only' : 'sr-only'}" role="status">{#if waiting}<a class="link" href="#board-waiting">{t('waiting', { count: waiting })}</a>{/if}</p>
            {#if cards.length}
              <div class="grid items-start gap-4 md:grid-cols-2 xl:grid-cols-4">
                {#each COLUMNS as column (column)}<BoardColumn {column} cards={columns[column]} workspace={id} {tools} onopen={openCard} />{/each}
              </div>
            {:else}
              <div class="card"><EmptyState icon="layout-dashboard" title={t('none')} text={t('noneTextAll')}><button type="button" class="btn btn-sm" onclick={() => (open = { kind: 'new' })}><Icon name="plus" />{t('add')}</button>{@render buttons()}</EmptyState></div>
            {/if}
          {/snippet}
        </Load>
      {/if}
    {/snippet}
  </Load>
</Page>

{#if open && workspace && coding.data}
  {const { tools } = $derived(coding.data)}
  {#if open.kind === 'new'}<CardForm {workspace} {tools} {cards} onsaved={(task) => close(task, true)} onclose={() => close()} />
  {:else if open.kind === 'edit'}{const { seen } = $derived(open)}<CardForm {workspace} {tools} {cards} old={seen} onsaved={() => (open = { kind: 'start', card: seen.card })} onclose={() => close(seen.card.id)} />
  {:else if open.kind === 'start'}{const { card } = $derived(open)}<StartCard id={card.id} title={card.title} {workspace} coding={coding.data} {cards} onedit={(seen) => (open = { kind: 'edit', seen })} onstarted={(console) => started(card.id, console)} onclose={() => close(card.id)} />
  {:else if open.kind === 'look' && looked}
    {const card = $derived(looked)}
    <CardDialog {card} place={placeOf(card, workspace.consoles)} {workspace} {tools} connected={hasRepository(sources)} onfinish={() => (open = { kind: 'finish', card })} onclose={() => close(card.id)} />
  {:else if open.kind === 'finish'}{const { card } = $derived(open)}<FinishCard {card} {workspace} connected={hasRepository(sources)} onclose={() => close(card.id)} />
  {:else if open.kind === 'issues'}<Issues {sources} {cards} {tools} onconnect={() => (open = { kind: 'connect' })} onclose={() => close()} />
  {:else if open.kind === 'connect'}<SourceForm {workspace} {cards} onsaved={() => (open = { kind: 'issues' })} onclose={() => close()} />{/if}
{/if}
