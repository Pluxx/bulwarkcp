<script lang="ts">
  import Targets from '#lib/features/backups/Targets.svelte';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if allowed('listBackupTargets')}<Targets />{:else}<Forbidden />{/if}
