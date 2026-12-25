<script lang="ts">
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import Dialog from '#lib/ui/Dialog.svelte';
  import EmptyState from '#lib/ui/EmptyState.svelte';
  import Icon from '#lib/ui/Icon.svelte';
  import Skeleton from '#lib/ui/Skeleton.svelte';

  const t = messages('sites.imageView', { size: '{width} × {height} pixels, {bytes}', broken: 'This image cannot be shown', brokenText: 'It is damaged, or this browser does not know the format. You can still download it.', download: 'Download', close: 'Close' });
  let { name, size, src, onclose }: { name: string; size: number; src: string; onclose: () => void } = $props();
  let phase = $state<'loading' | 'shown' | 'broken'>('loading');
  let pixels = $state.raw({ width: 0, height: 0 });
  function shown({ currentTarget }: Event) {
    const { naturalWidth: width, naturalHeight: height } = currentTarget as HTMLImageElement;
    pixels = { width, height };
    phase = 'shown';
  }
  /** Closing stops a download that still runs. */
  const load = (image: HTMLImageElement) => {
    image.src = src;
    return () => image.removeAttribute('src');
  };
</script>

<Dialog title={name} size="lg" {onclose}>
  {#if phase === 'broken'}<EmptyState icon="file" title={t('broken')} text={t('brokenText')} heading="h3" />
  {:else}
    {#if phase === 'loading'}<Skeleton class="h-64" />{/if}
    <img
      {@attach load} alt={name} class="mx-auto max-h-[60dvh] max-w-full bg-surface-3 object-contain {phase === 'loading' ? 'sr-only' : ''}"
      onload={shown} onerror={() => (phase = 'broken')}
    />
  {/if}
  {#if phase === 'shown'}<p class="mt-3 text-center text-xs text-muted">{t('size', { ...pixels, bytes: bytes(size) })}</p>{/if}
  {#snippet footer()}
    <a class="btn" href={src} download={name}><Icon name="download" />{t('download')}</a>
    <button type="button" class="btn" onclick={onclose}>{t('close')}</button>
  {/snippet}
</Dialog>
