<script lang="ts">
  import AppPage from '#lib/features/apps/AppPage.svelte';
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
  import Gate from '#lib/features/sites/Gate.svelte';
  import { can, feature } from '#lib/session.svelte.ts';
</script>

{#if can('admin') && !feature('docker')}<FeatureGate name="docker" icon="docker" />{:else}<Gate needs="getApp"><AppPage /></Gate>{/if}
