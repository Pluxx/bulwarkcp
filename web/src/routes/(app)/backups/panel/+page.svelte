<script lang="ts">
  import PanelBackup from '#lib/features/panel-backup/PanelBackup.svelte';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if allowed('getPanelBackup')}<PanelBackup />{:else}<Forbidden />{/if}
