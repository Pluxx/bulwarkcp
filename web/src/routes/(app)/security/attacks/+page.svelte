<script lang="ts">
  import AttackMap from '#lib/features/security/attacks/AttackMap.svelte';
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
  import { mayCall } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if mayCall('getAttacks')}<FeatureGate name="attackmap" icon="map"><AttackMap /></FeatureGate>{:else}<Forbidden />{/if}
