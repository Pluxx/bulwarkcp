<script lang="ts">
  import Repair from '#lib/features/system/Repair.svelte';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if allowed('getRepair')}<Repair />{:else}<Forbidden />{/if}
