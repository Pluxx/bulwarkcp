<script lang="ts">
  import type { Snippet } from 'svelte';
  import State from '#lib/ui/State.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { alertHref, type Alert } from './alerts.ts';

  /** One open alert. The whole row leads to where it can be solved; `children` are buttons beside it. */
  let { alert, heading = 'p', onopen, children }: { alert: Alert; heading?: 'p' | 'h3'; onopen?: () => void; children?: Snippet } = $props();
  const href = $derived(alertHref(alert));
</script>

<li class="relative flex flex-wrap items-center gap-x-3 gap-y-1.5 px-4 py-2.5 text-[13px] {href ? 'hover:bg-surface-3' : ''}">
  <div class="min-w-0 flex-1 basis-52">
    <svelte:element this={heading} class="font-medium">
      {#if href}<a class="link after:absolute after:inset-0 focus-visible:outline-none focus-visible:after:outline-2 focus-visible:after:-outline-offset-2 focus-visible:after:outline-focus" {href} onclick={onopen}>{alert.title}</a>
      {:else}{alert.title}{/if}
    </svelte:element>
    <p class="break-words text-muted">{alert.detail}</p>
    <p class="mt-0.5 text-xs text-subtle"><Time at={alert.opened_at} /></p>
  </div>
  {#if children}<div class="relative z-1 flex gap-2 empty:hidden">{@render children()}</div>{/if}
  <State state={alert.severity} />
</li>
