<script lang="ts">
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
  import Gate from '#lib/features/sites/Gate.svelte';
  import SiteRequests from '#lib/features/sites/traffic/SiteRequests.svelte';
</script>

<FeatureGate name="traffic" icon="chart"><Gate needs="getSiteRequests"><SiteRequests /></Gate></FeatureGate>
