<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from './Icon.svelte';

  /** A message inside the page. Errors are announced at once. */
  let { type = 'info', children }: { type?: 'info' | 'warning' | 'error' | 'success'; children: Snippet } = $props();
  const look = { info: ['info', 'text-info', 'bg-info-soft'], warning: ['triangle-alert', 'text-warning', 'bg-warning-soft'], error: ['circle-alert', 'text-danger', 'bg-danger-soft'], success: ['circle-check', 'text-success', 'bg-success-soft'] } as const;
</script>

<div class="flex items-start gap-2.5 rounded-lg {look[type][2]} px-3.5 py-2.5 text-[13px]" role={type === 'error' ? 'alert' : undefined}>
  <Icon name={look[type][0]} class="mt-0.5 {look[type][1]}" />
  <div class="min-w-0 flex-1">{@render children()}</div>
</div>
