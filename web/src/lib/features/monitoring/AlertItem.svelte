<script lang="ts">
  import type { Snippet } from 'svelte';
  import { page } from '$app/state';
  import Icon from '#lib/ui/Icon.svelte';
  import { stateLook } from '#lib/ui/State.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { alertHref, alertPlace, markRead, type Alert } from './alerts.ts';

  /**
   * One open alert, as a box in the colour of its severity. The whole box leads to where it can be solved; `children` are buttons beside it. A brief one has no detail and
   * leads to the page with all alerts, or stays as it is for people who can't open that page.
   */
  let { alert, brief = false, heading = 'p', onopen, children }: { alert: Alert; brief?: boolean; heading?: 'p' | 'h3'; onopen?: () => void; children?: Snippet } = $props();
  const BOX: Record<string, string> = { danger: 'bg-danger-soft ring-danger', warning: 'bg-warning-soft ring-warning', info: 'bg-info-soft ring-info' };
  const INK: Record<string, string> = { danger: 'text-danger', warning: 'text-warning', info: 'text-info' };
  const look = $derived(stateLook(alert.severity));
  const place = $derived(brief ? alertPlace(alert.id) : undefined);
  const href = $derived(place ?? alertHref(alert));
  const chosen = $derived(!brief && page.url.hash === `#alert-${alert.id}`);

  /** The browser itself looks for the row before the alerts are loaded. */
  const show = (row: HTMLElement) => {
    if (chosen) row.scrollIntoView({ block: 'center' });
  };
</script>

<li {@attach show} id={brief ? undefined : `alert-${alert.id}`} class="relative flex flex-wrap items-start gap-x-3 gap-y-1.5 rounded-sm px-3 py-2 text-[13px] ring-inset {BOX[look.tone] ?? 'bg-surface-3'} {href ? 'hover:ring-1' : ''} {chosen ? 'ring-2' : ''}">
  <Icon name={look.icon} class="mt-0.5 {INK[look.tone] ?? 'text-muted'}" />
  <div class="min-w-0 flex-1">
    <span class="sr-only">{look.word}:</span>
    <svelte:element this={heading} class="font-medium {place ? 'line-clamp-2 break-words' : ''}">
      {#if href}<a class="link after:absolute after:inset-0 focus-visible:outline-none focus-visible:after:outline-2 focus-visible:after:-outline-offset-2 focus-visible:after:outline-focus" {href} onclick={() => { void markRead([alert]); onopen?.(); }}>{alert.title}</a>
      {:else}{alert.title}{/if}
    </svelte:element>
    {#if !place}<p class="break-words text-muted">{alert.detail}</p>{/if}
    <p class="mt-0.5 text-xs text-muted"><Time at={alert.opened_at} /></p>
  </div>
  {#if children}<div class="relative z-1 flex gap-2 empty:hidden">{@render children()}</div>{/if}
</li>
