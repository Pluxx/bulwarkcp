<script lang="ts">
  import ProcessList from '#lib/features/system/ProcessList.svelte';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if allowed('listProcesses')}<ProcessList />{:else}<Forbidden />{/if}
