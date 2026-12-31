<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';
  import { countryName, isCountry } from './countries.ts';

  const t = messages('flag', { unknown: 'Unknown country' });
  /** Flag of a country: a file of its own that loads when it is shown. */
  let { code, named = false }: { code: string; /** The name of the country stands next to it. */ named?: boolean } = $props();
  const known = $derived(isCountry(code));
  const name = $derived(known ? countryName(code) : t('unknown'));
</script>

<span class="inline-flex h-3.5 w-[21px] shrink-0 items-center justify-center overflow-hidden rounded-[2px] bg-surface-3 align-[-2px] text-[10px] leading-none text-muted outline outline-border" data-tip={named ? undefined : name}>
  {#if known}<img src="{__FLAGS__}/{code}.svg" alt={named ? '' : name} width="21" height="14" loading="lazy" decoding="async" />
  {:else}<span aria-hidden="true">?</span>{#if !named}<span class="sr-only">{name}</span>{/if}{/if}
</span>
