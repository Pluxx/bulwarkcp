<script lang="ts">
  import ServerMonitor from '#lib/features/monitoring/ServerMonitor.svelte';
  import TrafficMonths from '#lib/features/monitoring/TrafficMonths.svelte';
  import ServerHardware from '#lib/features/overview/ServerHardware.svelte';
  import { allowed } from '#lib/session.svelte.ts';
</script>

{#if allowed('getHardware')}<ServerHardware />{/if}
<ServerMonitor />
{#if allowed('getServerTraffic')}<TrafficMonths />{/if}
