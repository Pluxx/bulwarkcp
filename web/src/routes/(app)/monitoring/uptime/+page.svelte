<script lang="ts">
  import UptimeList from '#lib/features/monitoring/UptimeList.svelte';
  import FeatureGate from '#lib/features/settings/FeatureGate.svelte';
</script>

<FeatureGate name="uptime" icon="heartbeat"><UptimeList /></FeatureGate>
