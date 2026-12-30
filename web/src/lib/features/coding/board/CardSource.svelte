<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import { toolName, type Tool } from '../queries.ts';
  import { httpsLink, issueNumber, type Card } from './board.ts';

  const t = messages('coding.board.source', { all: 'whole workspace', issue: 'Issue {number}', newTab: '(opens in a new tab)' });
  /** Agent, folder and issue of a task in one line. */
  let { card, tools, linked = false }: { card: Card; tools: Tool[]; linked?: boolean } = $props();
  const link = $derived(httpsLink(card.link));
  const issue = $derived(t('issue', { number: `#${issueNumber(card.link)}` }));
</script>

<p class="flex flex-wrap gap-x-2 text-xs text-muted">
  <span>{toolName(tools, card.tool)}</span><span class="min-w-0 [overflow-wrap:anywhere]">{card.folder === '.' ? t('all') : card.folder}</span>
  {#if card.link}{#if linked && link}<a class="link" href={link} target="_blank" rel="noopener noreferrer">{issue} <span class="sr-only">{t('newTab')}</span></a>{:else}<span>{issue}</span>{/if}{/if}
</p>
