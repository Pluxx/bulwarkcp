<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { tick } from 'svelte';
  import AlertAction from '#lib/features/monitoring/AlertAction.svelte';
  import AlertItem from '#lib/features/monitoring/AlertItem.svelte';
  import AlertRead from '#lib/features/monitoring/AlertRead.svelte';
  import { alertsOptions, markRead } from '#lib/features/monitoring/alerts.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Popover from '#lib/ui/Popover.svelte';
  import { mayOpen } from './nav.ts';

  const t = messages('shell.alerts', { none: 'No new alerts', fresh: '1 new alert|{count} new alerts', still: 'Nothing new. 1 alert is still open.|Nothing new. {count} alerts are still open.', readAll: 'Mark all as read', all: 'All alerts', calm: 'Everything is fine.', failed: 'Alerts could not be loaded', loading: 'Loading alerts', retry: 'Try again' });
  const alerts = createQuery(() => alertsOptions(true));
  /** What was read stays on the overview and under Monitoring until it is solved. */
  const fresh = $derived(alerts.data?.filter(({ read }) => !read) ?? []);
  const count = $derived(fresh.length);
  const open = $derived(alerts.data?.length ?? 0);
  let box = $state<HTMLElement>();
  /** The button that was pressed is gone. */
  async function keepFocus() {
    await tick();
    [...(box?.querySelectorAll<HTMLElement>('button, a') ?? [])].find((one) => !one.closest('[inert]'))?.focus(); // what fades out is inert
  }
  /** Not knowing is not the same as nothing being wrong. */
  const label = $derived(count ? t('fresh', { count }) : alerts.data ? t('none') : alerts.isError ? t('failed') : t('loading'));
</script>

<Popover {label} class="btn btn-ghost btn-icon relative">
  {#snippet trigger()}
    <Icon name="bell" />
    {#if count}<span class="absolute end-0.5 top-0.5 min-w-4 rounded-sm bg-danger px-1 text-center text-[10px] leading-4 font-semibold text-danger-fg" aria-hidden="true">{count}</span>
    {:else if alerts.isError && !alerts.data}<span class="absolute end-0.5 top-0.5 bg-surface text-warning" aria-hidden="true"><Icon name="triangle-alert" class="size-3.5" /></span>{/if}
  {/snippet}
  {#snippet children(close)}
    <div bind:this={box} tabindex="-1" class="w-88 max-w-[calc(100vw-1rem)]">
      {#if count}
        <ul class="space-y-1.5 p-2">
          {#each fresh.slice(0, 6) as alert (alert.id)}
            <AlertItem {alert} brief onopen={close}><AlertAction {alert} /><AlertRead {alert} onread={keepFocus} /></AlertItem>
          {/each}
        </ul>
        <button type="button" class="menu-item w-full border-t border-border" onclick={() => { void markRead(fresh); void keepFocus(); }}><Icon name="check" />{t('readAll')}</button>
      {:else if alerts.isError && !alerts.data}
        <div class="flex flex-wrap items-center gap-2 px-3 py-3 text-[13px]"><Icon name="triangle-alert" class="text-warning" /><span class="me-auto" role="status">{t('failed')}</span><button type="button" class="btn btn-sm" onclick={() => alerts.refetch()}>{t('retry')}</button></div>
      {:else if !alerts.data}
        <p class="px-3 py-3 text-[13px] text-muted" role="status">{t('loading')}</p>
      {:else if open}
        <p class="px-3 py-3 text-[13px] text-muted">{t('still', { count: open })}</p>
      {:else}
        <p class="flex items-center gap-2 px-3 py-3 text-[13px] text-muted"><Icon name="circle-check" class="text-success" />{t('calm')}</p>
      {/if}
      {#if mayOpen('/monitoring/alerts')}<a class="menu-item border-t border-border" href="/monitoring/alerts" onclick={close}><Icon name="bell" />{t('all')}</a>{/if}
    </div>
  {/snippet}
</Popover>
