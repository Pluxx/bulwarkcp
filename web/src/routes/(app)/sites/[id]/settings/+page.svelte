<script lang="ts">
  import Gate from '#lib/features/sites/Gate.svelte';
  import SiteSettings from '#lib/features/sites/settings/SiteSettings.svelte';
</script>

<Gate needs="updateSite"><SiteSettings /></Gate>
