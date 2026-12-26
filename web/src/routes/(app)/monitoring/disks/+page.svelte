<script lang="ts">
  import DiskHealth from '#lib/features/monitoring/DiskHealth.svelte';
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
  import { can } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if can('admin')}<FeatureGate name="diskhealth" icon="hard-drive"><DiskHealth /></FeatureGate>{:else}<Forbidden />{/if}
