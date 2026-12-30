<script lang="ts">
  import { page } from '$app/state';
  import CodingPage from '#lib/features/coding/CodingPage.svelte';
  import WorkspaceChanges from '#lib/features/coding/WorkspaceChanges.svelte';
  import { allowed } from '#lib/session.svelte.ts';
</script>

<!-- The first page says why there is nothing, and offers to switch it on. -->
{#if allowed('getCoding')}{#key page.params.id}<WorkspaceChanges id={Number(page.params.id)} />{/key}{:else}<CodingPage />{/if}
