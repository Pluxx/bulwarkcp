<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { messages } from '#lib/i18n/index.ts';
  import { allowed } from '#lib/session.svelte.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import Load from '#lib/ui/Load.svelte';
  import Section from '#lib/ui/Section.svelte';
  import State from '#lib/ui/State.svelte';
  import Time from '#lib/ui/Time.svelte';
  import { checkImages, stackImagesOptions, updateImages, type StackImage } from './images.ts';
  import type { Stack } from './stack.ts';

  const t = messages('docker.images', {
    title: 'Images', check: 'Look for newer ones', update: 'Update images', checked: 'Last look:', never: 'Nobody has looked for newer images yet.', none: 'This stack has no images yet.',
    current: 'Up to date', newer: 'Newer one available', pinned: 'Fixed version', built: 'Built here', unknown: 'Not known', pinnedText: 'The Compose file names this exact image, so it stays as it is.', unknownText: 'The registry gave no answer.',
  });
  const LOOK: Record<StackImage['state'], string> = { current: 'ok', newer: 'info', pinned: 'none', built: 'none', unknown: 'unknown' };
  let { stack }: { stack: Stack } = $props();
  const query = createQuery(() => stackImagesOptions(stack.id));
  /** The new images are tried by running them. */
  const running = $derived(stack.state === 'active');
  let busy = $state(false);
  async function run(work: () => Promise<unknown>) {
    if (busy) return;
    busy = true;
    await work();
    busy = false;
  }
</script>

<Section title={t('title')}>
  {#snippet actions()}
    {#if allowed('checkStackImages')}<button type="button" class="btn btn-sm" aria-disabled={busy} onclick={() => run(() => checkImages(stack.id))}><Icon name={busy ? 'loader' : 'refresh'} class={busy ? 'spin' : ''} />{t('check')}</button>{/if}
    {#if running && allowed('updateStackImages') && query.data?.images.some(({ state }) => state === 'newer')}<button type="button" class="btn btn-sm btn-primary" disabled={busy} onclick={() => run(() => updateImages(stack))}><Icon name="download" />{t('update')}</button>{/if}
  {/snippet}
  <Load {query} rows={2}>
    {#snippet children({ images, checked_at })}
      {#if images.length}
        <ul class="divide-y divide-border">
          {#each images as { image, state } (image)}
            <li class="flex items-start gap-3 px-4 py-2.5 text-[13px]">
              <div class="min-w-0 flex-1">
                <p class="font-mono text-xs leading-5 break-all">{image}</p>
                {#if state === 'pinned'}<p class="text-xs text-muted">{t('pinnedText')}</p>{:else if state === 'unknown' && checked_at}<p class="text-xs text-muted">{t('unknownText')}</p>{/if}
              </div>
              <State state={LOOK[state]} label={t(state)} />
            </li>
          {/each}
        </ul>
      {/if}
      <p class="px-4 py-3 text-xs text-muted {images.length ? 'border-t border-border' : ''}">{#if checked_at}{#if !images.length}{t('none')}{' '}{/if}{t('checked')} <Time at={checked_at} />{:else}{t('never')}{/if}</p>
    {/snippet}
  </Load>
</Section>
