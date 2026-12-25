<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { afterNavigate } from '$app/navigation';
  import { attempt } from '#lib/attempt.ts';
  import { end, keptOptions, refreshKept, reopen, terminalPages, wanted } from '#lib/features/sites/terminal/kept.svelte.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Popover from '#lib/ui/Popover.svelte';
  import Time from '#lib/ui/Time.svelte';

  const t = messages('shell.terminals', { label: '1 terminal in the background|{count} terminals in the background', open: 'Open', openOf: 'Open the terminal of {site}', end: 'End', endOf: 'End the terminal of {site}', since: 'Opened', none: 'No terminal runs in the background.' });
  const terminals = createQuery(keptOptions);
  const count = $derived(terminals.data?.length ?? 0);
  // Somebody went elsewhere instead: it must not open by itself on a later visit.
  afterNavigate(({ to }) => {
    if (wanted.current && !terminalPages(wanted.current.site_id).includes(to?.url.pathname ?? '')) wanted.current = undefined;
  });
  /** The list stays while it is open, also when its last entry goes. */
  let shown = $state(false);
  function watch() {
    shown = true;
    void refreshKept(); // one may have ended by itself
    return () => (shown = false);
  }
</script>

{#if count || shown}
  <Popover label={count ? t('label', { count }) : t('none')} class="btn btn-ghost btn-icon relative">
    {#snippet trigger()}
      <Icon name="terminal" />
      {#if count}<span class="absolute end-0.5 top-0.5 min-w-4 rounded-sm bg-accent-fill px-1 text-center text-[10px] leading-4 font-semibold text-accent-fg" aria-hidden="true">{count}</span>{/if}
    {/snippet}
    {#snippet children(close)}
      <div class="w-80 max-w-[calc(100vw-1rem)]" {@attach watch}>
        {#if count}
          <ul class="divide-y divide-border">
            {#each terminals.data! as terminal (terminal.id)}
              <li class="flex items-center gap-2 px-3 py-2.5">
                <div class="min-w-0 flex-1"><p class="truncate text-[13px] font-medium">{terminal.site}</p><p class="text-xs text-muted">{t('since')} <Time at={terminal.opened_at} /></p></div>
                <button type="button" class="btn btn-sm" aria-label={t('endOf', { site: terminal.site })} onclick={() => attempt(() => end(terminal))}>{t('end')}</button>
                <button type="button" class="btn btn-sm btn-primary" aria-label={t('openOf', { site: terminal.site })} onclick={() => { close(); void reopen(terminal); }}>{t('open')}</button>
              </li>
            {/each}
          </ul>
        {:else}<p class="px-3 py-3 text-[13px] text-muted" role="status">{t('none')}</p>{/if}
      </div>
    {/snippet}
  </Popover>
{/if}
