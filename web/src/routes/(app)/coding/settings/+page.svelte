<script lang="ts">
  import CodingPage from '#lib/features/coding/CodingPage.svelte';
  import CodingSettings from '#lib/features/coding/CodingSettings.svelte';
  import { allowed } from '#lib/session.svelte.ts';
</script>

<!-- The first page says why there is nothing, and offers to switch it on. -->
{#if allowed('getCoding')}<CodingSettings />{:else}<CodingPage />{/if}
