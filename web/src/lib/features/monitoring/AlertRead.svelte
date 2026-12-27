<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import { markRead, type Alert } from './alerts.ts';

  const t = messages('monitoring.alertRead', { one: 'Mark as read' });
  /** Takes the alert off the bell. It stays open until the problem is solved. */
  let { alert, onread }: { alert: Alert; onread?: () => void } = $props();
</script>

{#if !alert.read}
  <button type="button" class="btn btn-ghost btn-sm btn-icon" aria-label="{t('one')}: {alert.title}" title={t('one')} onclick={() => { void markRead([alert]); onread?.(); }}><Icon name="check" /></button>
{/if}
