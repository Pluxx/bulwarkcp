<script lang="ts">
  import Gate from '#lib/features/sites/Gate.svelte';
  import SiteLogs from '#lib/features/sites/SiteLogs.svelte';
</script>

<Gate needs="getSiteLogs"><SiteLogs /></Gate>
