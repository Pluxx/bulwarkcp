<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';

  const t = messages('coding.board.text', { empty: 'No more than the title.' });
  /** Often the words of somebody else: always plain text. */
  let { label, text }: { label: string; text: string } = $props();
  const uid = $props.id();
</script>

<div class="grid gap-1">
  <h3 id={uid} class="text-[13px] font-semibold">{label}</h3>
  {#if text}
    <!-- svelte-ignore a11y_no_noninteractive_tabindex (it scrolls with the keyboard) -->
    <div class="max-h-72 overflow-y-auto rounded-sm border border-border bg-surface-2 px-3 py-2 text-[13px] [overflow-wrap:anywhere] whitespace-pre-wrap" role="region" aria-labelledby={uid} tabindex="0">{text}</div>
  {:else}<p class="text-[13px] text-muted">{t('empty')}</p>{/if}
</div>
