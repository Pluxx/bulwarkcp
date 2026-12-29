<script lang="ts" module>
  import { createSubscriber } from 'svelte/reactivity';

  /** One timer for all relative times on screen. */
  const subscribe = createSubscriber((update) => {
    const timer = setInterval(() => !document.hidden && update(), 30_000);
    return () => clearInterval(timer);
  });
</script>

<script lang="ts">
  import { dateTime, relative } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import { tip } from './tip.ts';

  const t = messages('ui.time', { never: 'never' });
  /** Unix seconds as "3 minutes ago", with the exact time as tooltip. 0 means never. */
  let { at, exact = false }: { at: number | undefined; exact?: boolean } = $props();
  const text = $derived.by(() => {
    if (!at) return t('never');
    if (exact) return dateTime(at);
    subscribe();
    return relative(at);
  });
</script>

{#if at}<time datetime={new Date(at * 1000).toISOString()} {...tip(dateTime(at))}>{text}</time>{:else}{text}{/if}
