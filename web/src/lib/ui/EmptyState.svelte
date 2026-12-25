<script lang="ts">
  import type { Snippet } from 'svelte';
  import Icon from './Icon.svelte';
  import type { IconName } from './icons.ts';

  let { icon, title, text, heading = 'h2', children }: { icon: IconName; title: string; text?: string; heading?: 'h1' | 'h2' | 'h3'; children?: Snippet } = $props();
</script>

<div class="flex flex-col items-center gap-1 px-4 py-10 text-center">
  <Icon name={icon} class="size-6 text-subtle" />
  <svelte:element this={heading} class="mt-1 text-[15px] font-semibold">{title}</svelte:element>
  {#if text}<p class="max-w-md text-[13px] text-muted">{text}</p>{/if}
  {#if children}<div class="mt-3 flex flex-wrap justify-center gap-2">{@render children()}</div>{/if}
</div>
