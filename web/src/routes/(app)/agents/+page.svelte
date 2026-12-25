<script lang="ts">
  import ChangeList from '#lib/features/agents/ChangeList.svelte';
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
  import { feature } from '#lib/session.svelte.ts';
</script>

<!-- Both features propose changes. -->
{#if feature('agents')}<ChangeList />{:else}<FeatureGate name="assistant" icon="sparkles"><ChangeList /></FeatureGate>{/if}
