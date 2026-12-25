<script lang="ts">
  import { messages } from '#lib/i18n/index.ts';

  const t = messages('ui.skeleton', { loading: 'Loading' });
  /** `rows` of a table or list; give `class` a height for a single block. */
  let { rows, class: classes = 'h-24' }: { rows?: number; class?: string } = $props();
</script>

<div class="late" role="status">
  <span class="sr-only">{t('loading')}</span>
  {#if rows}
    <div class="divide-y divide-border">
      {#each { length: rows } as _, i (i)}
        <div class="flex h-9 items-center gap-4 px-3"><div class="skeleton h-3 w-1/3"></div><div class="skeleton h-3 w-1/5"></div><div class="skeleton ms-auto h-3 w-16"></div></div>
      {/each}
    </div>
  {:else}
    <div class="skeleton {classes}"></div>
  {/if}
</div>
