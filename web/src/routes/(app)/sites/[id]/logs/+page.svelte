<script lang="ts">
  import Gate from '#lib/features/sites/Gate.svelte';
  import SiteLogPage from '#lib/features/sites/SiteLogPage.svelte';
</script>

<Gate needs="getSiteLogs"><SiteLogPage /></Gate>
