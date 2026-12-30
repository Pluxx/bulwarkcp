<script lang="ts">
  import { createQuery } from '@tanstack/svelte-query';
  import { hardwareOptions } from '#lib/features/system/queries.ts';
  import { bytes } from '#lib/format.ts';
  import { messages } from '#lib/i18n/index.ts';
  import UsageBar from '#lib/ui/UsageBar.svelte';
  import { memoryNeed } from './need.ts';
  import { memoryText } from './words.ts';

  const t = messages('docker.need', { size: '{size} memory', of: '{size} of {free} free memory', ok: 'Fits well', tight: 'Tight', high: 'Likely too much' });
  /** An estimate: what an app may use at most, compared with what the server has free right now. */
  let { mb, class: classes = '' }: { mb: number; class?: string } = $props();
  const hardware = createQuery(hardwareOptions);
  const need = $derived(hardware.data && memoryNeed(mb, hardware.data.memory));
</script>

<!-- The bar only repeats the text, which is short enough for a list of links. Its place is kept, so that nothing jumps. -->
<span class="block text-xs text-subtle {classes}">
  {#if need}
    <span class="block" aria-hidden="true"><UsageBar label="" used={need.needed} total={need.free} tone={need.tone} /></span>
    <span class="mt-1 block"><span class="font-medium text-fg">{t(need.tone)}</span> · {t('of', { size: memoryText(mb), free: bytes(need.free) })}</span>
  {:else}
    {#if hardware.isPending}<span class="fill-bar block"></span>{/if}
    <span class="mt-1 block">{t('size', { size: memoryText(mb) })}</span>
  {/if}
</span>
