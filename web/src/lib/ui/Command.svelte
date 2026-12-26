<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import CopyButton from './CopyButton.svelte';

  const t = messages('ui.command', { copy: 'Copy command' });
  /** A command for a terminal elsewhere. */
  let { value }: { value: string } = $props();
</script>

<div class="flex items-center gap-1 rounded-md border border-border bg-surface-2 ps-3 pe-1 text-fg">
  <code class="min-w-0 flex-1 py-1.5 text-xs break-words">{value}</code><CopyButton {value} label={t('copy')} />
</div>
