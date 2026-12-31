<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import { fold, glide } from '#lib/ui/motion.ts';
  import type { Tool } from '../queries.ts';
  import type { Column, Placed } from './board.ts';
  import BoardCard from './BoardCard.svelte';

  const t = messages('coding.board.columns', {
    todo: 'To do', working: 'At work', waiting: 'Waits for you', done: 'Done', noTodoAll: 'Nothing planned. Write a task down, or get some from GitHub, GitLab or Trello.', noWorking: 'No agent is at work.', noWaiting: 'Nothing waits for you.', noDone: 'Finished tasks stay here for 90 days.', more: 'Show 1 more|Show {count} more',
  });
  const EMPTY = { todo: 'noTodoAll', working: 'noWorking', waiting: 'noWaiting', done: 'noDone' } as const;
  const STEP = 20;
  let { column, cards, workspace, tools, onopen }: { column: Column; cards: Placed[]; workspace: number; tools: Tool[]; onopen: (placed: Placed) => void } = $props();
  let most = $state(STEP);
  const hidden = $derived(cards.length - most);
</script>

<section class="grid content-start gap-2.5 rounded-lg border border-border bg-surface-2 p-2.5" aria-labelledby="board-{column}">
  <header class="flex items-baseline justify-between gap-2 px-1"><h2 id="board-{column}" tabindex="-1" class="text-[13px] font-semibold">{t(column)}</h2><span class="text-xs text-muted tabular-nums">{cards.length}</span></header>
  {#if cards.length}
    <ul class="grid gap-2.5">
      {#each cards.slice(0, most) as placed (placed.card.id)}
        <li class="card grid gap-2 p-3 {placed.place.reason === 'asks' ? 'border-warning' : ''}" in:fold animate:glide><BoardCard {placed} {workspace} {tools} onopen={() => onopen(placed)} /></li>
      {/each}
    </ul>
    {#if hidden > 0}<button type="button" class="btn btn-sm" onclick={() => (most += STEP)}>{t('more', { count: Math.min(hidden, STEP) })}</button>{/if}
  {:else}<p class="px-1 pb-1 text-xs text-muted">{t(EMPTY[column])}</p>{/if}
</section>
