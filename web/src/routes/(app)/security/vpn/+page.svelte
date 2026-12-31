<script lang="ts">
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
  import VpnPage from '#lib/features/vpn/VpnPage.svelte';
  import { can } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if can('admin')}<FeatureGate name="vpn" icon="vpn"><VpnPage /></FeatureGate>{:else}<Forbidden />{/if}
