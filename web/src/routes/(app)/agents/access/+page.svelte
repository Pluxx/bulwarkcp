<script lang="ts">
  import AgentList from '#lib/features/agents/AgentList.svelte';
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
  import { can } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if can('admin')}<FeatureGate name="agents" icon="bot"><AgentList /></FeatureGate>{:else}<Forbidden />{/if}
