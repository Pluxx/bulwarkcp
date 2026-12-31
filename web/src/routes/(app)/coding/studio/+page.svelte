<script lang="ts">
  import CodingPage from '#lib/features/coding/CodingPage.svelte';
  import StudioPage from '#lib/features/coding/StudioPage.svelte';
  import { allowed } from '#lib/session.svelte.ts';
</script>

<!-- The first page says why there is nothing, and offers to switch it on. -->
{#if allowed('getStudio')}<StudioPage />{:else}<CodingPage />{/if}
