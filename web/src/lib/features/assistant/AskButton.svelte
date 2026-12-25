<script lang="ts">
  import { assistantPanel } from '#lib/assistant.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';

  const t = messages('assistant.ask', { ask: 'Ask the assistant', label: 'Ask the assistant: {subject}' });
  /** Starts a conversation about something on the page. Nothing while the assistant is off, nothing sent before the click. */
  let { question, subject, onask }: { question: string; subject: string; onask?: () => void } = $props();
</script>

{#if allowed('askAssistant')}
  <button type="button" class="btn btn-sm" aria-label={t('label', { subject })} onclick={() => { onask?.(); assistantPanel.ask(question); }}><Icon name="message" />{t('ask')}</button>
{/if}
