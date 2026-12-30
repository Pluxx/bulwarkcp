<script lang="ts">
  import { page } from '$app/state';
  import BoardPage from '#lib/features/coding/board/BoardPage.svelte';
  import CodingPage from '#lib/features/coding/CodingPage.svelte';
  import { allowed } from '#lib/session.svelte.ts';
</script>

<!-- The first page says why there is nothing, and offers to switch it on. -->
{#if allowed('getBoard')}{#key page.params.id}<BoardPage id={Number(page.params.id)} />{/key}{:else}<CodingPage />{/if}
