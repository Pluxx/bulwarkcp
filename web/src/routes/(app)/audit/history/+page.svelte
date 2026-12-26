<script lang="ts">
  import AllHistory from '#lib/features/history/AllHistory.svelte';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if allowed('listRevisions')}<AllHistory />{:else}<Forbidden />{/if}
