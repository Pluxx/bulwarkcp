<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import { toasts, type Toast } from '#lib/toast.svelte.ts';
  import Icon from './Icon.svelte';
  import { glide, leave } from './motion.ts';

  const t = messages('ui.toasts', { region: 'Messages', close: 'Close message' });
  const look = { success: ['circle-check', 'text-success'], error: ['circle-alert', 'text-danger'], warning: ['triangle-alert', 'text-warning'], info: ['info', 'text-info'], progress: ['loader', 'spin text-muted'] } as const;
  /** While it fades out it is no message any more. */
  const gone = ({ currentTarget }: { currentTarget: HTMLElement }) => (currentTarget.ariaHidden = 'true');
  const errors = $derived(toasts.list.filter(({ type }) => type === 'error'));
  const others = $derived(toasts.list.filter(({ type }) => type !== 'error'));
</script>

{#snippet message(toast: Toast)}
  <!-- svelte-ignore a11y_no_static_element_interactions -->
  <div
    class="toast popover flex items-start gap-2.5 p-3 text-[13px]"
    onpointerenter={() => (toasts.held = toast.id)} onpointerleave={({ currentTarget }) => currentTarget.contains(document.activeElement) || (toasts.held = undefined)} onfocusin={() => (toasts.held = toast.id)} onfocusout={({ currentTarget }) => currentTarget.matches(':hover') || (toasts.held = undefined)}
  >
    <Icon name={look[toast.type][0]} class="mt-0.5 {look[toast.type][1]}" />
    <div class="min-w-0 flex-1">
      <p class="font-medium break-words">{toast.message}</p>
      {#if toast.detail}<p class="mt-0.5 line-clamp-3 text-xs break-words text-muted">{toast.detail}</p>{/if}
      {#if toast.action}
        <button
          type="button"
          class="link mt-1.5 min-h-6 text-[13px]"
          onclick={() => {
            toast.action?.run();
            toasts.close(toast.id);
          }}>{toast.action.label}</button
        >
      {/if}
    </div>
    <button type="button" class="btn btn-ghost btn-sm btn-icon -m-1" aria-label={t('close')} onclick={() => toasts.close(toast.id)}><Icon name="x" /></button>
  </div>
{/snippet}

<!-- Two regions that are always there: errors interrupt a screen reader, everything else waits its turn. -->
<div class="pointer-events-none fixed inset-x-0 bottom-0 z-[100] p-4" role="region" aria-label={t('region')}>
  <div class="flex flex-col items-center gap-2 sm:items-end" aria-live="polite">{#each others as toast (toast.id)}<div class="pointer-events-auto w-full max-w-sm" animate:glide out:leave={{ y: 8 }} onoutrostart={gone}>{@render message(toast)}</div>{/each}</div>
  <div class="flex flex-col items-center gap-2 not-empty:mt-2 sm:items-end" aria-live="assertive">{#each errors as toast (toast.id)}<div class="pointer-events-auto w-full max-w-sm" animate:glide out:leave={{ y: 8 }} onoutrostart={gone}>{@render message(toast)}</div>{/each}</div>
</div>
