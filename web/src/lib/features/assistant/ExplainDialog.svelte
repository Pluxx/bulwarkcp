<script lang="ts">
  import type { Schemas } from '#lib/api/types.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import AiGate from './AiGate.svelte';
  import Explanation from './Explanation.svelte';
  import { tail } from './queries.ts';

  const t = messages('assistant.explain', { title: 'Explain: {subject}', close: 'Close' });
  type Props = { kind: Schemas['AiExplain']['kind']; text: string; subject: string; siteId?: number | undefined; onclose: () => void };
  let { kind, text, subject, siteId, onclose }: Props = $props();
</script>

<Dialog title={t('title', { subject })} {onclose}>
  <AiGate><Explanation {kind} text={tail(text)} {subject} {siteId} {onclose} /></AiGate>
  {#snippet footer()}<button type="button" class="btn" onclick={onclose}>{t('close')}</button>{/snippet}
</Dialog>
