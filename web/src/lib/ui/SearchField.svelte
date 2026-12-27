<script lang="ts">
  import Icon from './Icon.svelte';

  /** Search without a visible label, for a toolbar. `class` sets the width. */
  let { label, value = $bindable(), maxlength, small = true, class: classes }: { label: string; value: string; maxlength?: number; small?: boolean; class: string } = $props();
</script>

<div class="relative min-w-0 {classes}">
  <Icon name="search" class="pointer-events-none absolute start-2.5 top-1/2 size-3.5 -translate-y-1/2 text-subtle" />
  <input type="search" class="input ps-8 {small ? 'input-sm' : ''}" placeholder={label} aria-label={label} {maxlength} bind:value />
</div>
