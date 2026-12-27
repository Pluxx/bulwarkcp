<script lang="ts">
  import type { Snippet } from 'svelte';

  /** Content area below a PageHeader. */
  let { children }: { children: Snippet } = $props();
</script>

<div class="view grid grid-cols-[minmax(0,1fr)] gap-5 px-4 pt-5 pb-[calc(2.5rem+env(safe-area-inset-bottom))] sm:px-6">{@render children()}</div>
