<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import { maskEmails } from '#lib/mask.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import type { Tool } from '../queries.ts';
  import type { Placed } from './board.ts';
  import CardSource from './CardSource.svelte';
  import CardState from './CardState.svelte';

  const t = messages('coding.board.tile', { start: 'Start…', startName: 'Start: {title}', look: 'Look at it', lookName: 'Look at it: {title}', console: 'Open console', consoleName: 'Open console: {title}' });
  let { placed, workspace, tools, onopen }: { placed: Placed; workspace: number; tools: Tool[]; onopen: () => void } = $props();
  const { card, place } = $derived(placed);
  const title = $derived(maskEmails(card.title));
</script>

<h3 class="text-[13px] leading-5 font-semibold"><button type="button" id="task-{card.id}" class="min-h-6 w-full rounded-sm text-start [overflow-wrap:anywhere] underline-offset-3 hover:underline" onclick={onopen}>{title}</button></h3>
<CardSource {card} {tools} />
<CardState {card} {place} />
{#if place.column === 'todo'}<button type="button" class="btn btn-sm justify-self-start" aria-label={t('startName', { title })} onclick={onopen}><Icon name="play" />{t('start')}</button>
{:else if place.column === 'waiting'}<button type="button" class="btn btn-sm justify-self-start" aria-label={t('lookName', { title })} onclick={onopen}><Icon name="eye" />{t('look')}</button>
{:else if place.column === 'working'}<a class="btn btn-sm justify-self-start" href="/coding/{workspace}?console={card.console_id}" aria-label={t('consoleName', { title })}><Icon name="terminal" />{t('console')}</a>{/if}
