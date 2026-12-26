<script lang="ts">
  import ServerMonitor from '#lib/features/monitoring/ServerMonitor.svelte';
  import TrafficMonths from '#lib/features/monitoring/TrafficMonths.svelte';
  import { allowed } from '#lib/session.svelte.ts';
</script>

<ServerMonitor />
{#if allowed('getServerTraffic')}<TrafficMonths />{/if}
