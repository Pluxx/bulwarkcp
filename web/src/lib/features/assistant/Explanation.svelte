<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { keys } from '#lib/keys.ts';
  import Load from '#lib/ui/Load.svelte';
  import AskButton from './AskButton.svelte';
  import Markdown from './Markdown.svelte';

  const t = messages('assistant.explanation', { waiting: 'Reading it…', ai: 'Written by AI. It can be wrong, so check before you change something.', sent: 'What was sent', follow: 'Help me solve this: {subject}' });
  let { kind, text, subject, siteId, onclose }: { kind: Schemas['AiExplain']['kind']; text: string; subject: string; siteId?: number | undefined; onclose: () => void } = $props();
  // Kept while the tab is open: asking the same again would only cost tokens.
  const query = createQuery(() => ({
    queryKey: keys.ai.explain(kind, text), staleTime: Infinity, retry: false,
    queryFn: ({ signal }) => ok(api.POST('/ai/explain', { body: { kind, text, ...(siteId && { site_id: siteId }) }, signal })),
  }));
</script>

{#if query.isPending}<p class="mb-3 text-[13px] text-muted" role="status">{t('waiting')}</p>{/if}
<Load {query} rows={4}>
  {#snippet children(answer)}
    <Markdown text={answer.text} />
    <p class="mt-3 text-xs text-muted">{t('ai')}</p>
    <div class="mt-3"><AskButton {subject} question={`${t('follow', { subject })}\n\n${text.slice(-1500)}`} onask={onclose} /></div>
  {/snippet}
</Load>
<details class="mt-3 text-[13px]">
  <summary class="min-h-6 cursor-pointer">{t('sent')}</summary>
  <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
  <pre class="mt-1 max-h-52 overflow-auto rounded-md border border-border bg-surface-2 p-2 text-xs" tabindex="0">{text}</pre>
</details>
