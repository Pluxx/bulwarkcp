<script lang="ts">
  import type { Snippet } from 'svelte';
  import { messages } from '#lib/i18n/index.ts';
  import Icon from '#lib/ui/Icon.svelte';
  import type { IconName } from '#lib/ui/icons.ts';

  const t = messages('sites.tile', { failed: 'Could not be loaded', loading: 'Loading' });
  type Props = { icon: IconName; label: string; loading?: boolean; failed?: boolean; bad?: boolean; children: Snippet; note?: Snippet };
  /** One fact about the site: name, value and a line of explanation. */
  let { icon, label, loading = false, failed = false, bad = false, children, note }: Props = $props();
</script>

<li class="card min-w-0 px-3.5 py-2.5">
  <p class="flex items-center gap-1.5 text-xs text-muted"><Icon name={icon} class="size-3.5" />{label}</p>
  {#if loading}<p class="late py-2"><span class="sr-only">{t('loading')}</span><span class="skeleton block h-3 w-24"></span></p>
  {:else if failed}<p class="mt-1 flex items-center gap-1 text-[13px] text-danger"><Icon name="circle-alert" class="size-3.5" />{t('failed')}</p>
  {:else}
    <p class="mt-0.5 min-h-6 text-[15px] font-semibold">{@render children()}</p>
    {#if note}<div class="flex items-start gap-1 text-xs text-muted">{#if bad}<Icon name="triangle-alert" class="mt-0.5 size-3 text-warning" />{/if}<div class="min-w-0">{@render note()}</div></div>{/if}
  {/if}
</li>
