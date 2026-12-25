<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { assistantPanel } from '#lib/assistant.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import { leave } from '#lib/ui/motion.ts';
  import AiGate from './AiGate.svelte';
  import { chat } from './chat.svelte.ts';
  import Conversation from './Conversation.svelte';
  import ConversationList from './ConversationList.svelte';
  import { aiSettingsOptions } from './queries.ts';

  const t = messages('assistant', { title: 'Assistant', close: 'Close assistant', history: 'Conversations', fresh: 'New conversation' });
  let { onclose }: { onclose: () => void } = $props();
  let listing = $state(false);
  const settings = createQuery(aiSettingsOptions);
  /** Old conversations stay readable, also while the assistant can't answer. */
  const reading = $derived.by(() => {
    if (assistantPanel.question) return undefined;
    return chat.messages.length > 0 && settings.data && !settings.data.ready ? 'off' : chat.closed;
  });
  $effect(() => {
    if (assistantPanel.question) listing = false;
  });
</script>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<aside class="side-panel" aria-label={t('title')} tabindex="-1" {@attach (panel) => panel.focus()} out:leave|global={{ x: 24 }} onkeydown={(event) => event.key === 'Escape' && !event.defaultPrevented && onclose()}>
  <header class="flex h-14 shrink-0 items-center gap-1 border-b border-border ps-3 pe-2">
    <h2 class="me-auto text-[15px] font-semibold">{t('title')}</h2>
    <button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('fresh')} title={t('fresh')} onclick={() => { chat.open(); listing = false; }}><Icon name="plus" /></button>
    <button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('history')} title={t('history')} aria-pressed={listing} onclick={() => (listing = !listing)}><Icon name="history" /></button>
    <button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label={t('close')} onclick={onclose}><Icon name="x" /></button>
  </header>
  <div class="flex min-h-0 flex-1 flex-col overflow-y-auto">
    {#if listing}<ConversationList onopen={() => { assistantPanel.question = undefined; listing = false; }} />
    {:else if reading}<Conversation readonly={reading} />
    {:else}<AiGate><Conversation /></AiGate>{/if}
  </div>
</aside>
