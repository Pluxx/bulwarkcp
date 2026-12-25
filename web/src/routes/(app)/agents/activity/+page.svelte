<script lang="ts">
  import ToolCalls from '#lib/features/agents/ToolCalls.svelte';
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
  import { can } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if can('admin')}<FeatureGate name="agents" icon="bot"><ToolCalls /></FeatureGate>{:else}<Forbidden />{/if}
