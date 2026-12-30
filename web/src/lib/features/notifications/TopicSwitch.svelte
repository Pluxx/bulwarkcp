<script lang="ts">
  import Switch from '#lib/ui/Switch.svelte';
  import type { Topic } from './push.ts';
  import { pushWishes } from './wishes.svelte.ts';

  let { topic, label, text }: { topic: Topic; label: string; text?: string } = $props();
</script>

<div class="flex items-start justify-between gap-4 text-[13px]">
  <div class="min-w-0"><span aria-hidden="true">{label}</span>{#if text}<p class="text-xs text-muted">{text}</p>{/if}</div>
  <Switch {label} checked={pushWishes.current[topic]} disabled={!pushWishes.possible || pushWishes.busy} onchange={(wish) => pushWishes.change(topic, wish)} />
</div>
