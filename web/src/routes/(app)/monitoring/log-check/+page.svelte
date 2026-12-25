<script lang="ts">
  import LogCheck from '#lib/features/logcheck/LogCheck.svelte';
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
  import { can } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if can('admin')}<FeatureGate name="logcheck" icon="logs"><LogCheck /></FeatureGate>{:else}<Forbidden />{/if}
