<script lang="ts">
  import { page } from '$app/state';
  import SiteFrame from '#lib/features/sites/SiteFrame.svelte';
  import type { LayoutProps } from './$types';

  let { children }: LayoutProps = $props();
</script>

{#key page.params.id}<SiteFrame id={Number(page.params.id)}>{@render children()}</SiteFrame>{/key}
