<script lang="ts">
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';

  const t = messages('assistant.explain.button', { explain: 'Explain', label: 'Explain {subject}' });
  type Props = { kind: Schemas['AiExplain']['kind']; text: string | (() => string); subject: string; siteId?: number | undefined };
  /** Asks the assistant what an error or a log means. Nothing while the assistant is off, nothing sent before the click. */
  let { kind, text, subject, siteId }: Props = $props();
  let open = $state.raw<string>();
</script>

{#if allowed('explainText')}
  <button type="button" class="btn btn-sm" aria-label={t('label', { subject })} onclick={() => (open = typeof text === 'function' ? text() : text)}><Icon name="sparkles" />{t('explain')}</button>
  {#if open !== undefined}
    {#await import('./ExplainDialog.svelte') then { default: ExplainDialog }}<ExplainDialog {kind} text={open} {subject} {siteId} onclose={() => (open = undefined)} />{/await}
  {/if}
{/if}
