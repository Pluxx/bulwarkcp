<script lang="ts">
  import Gate from '#lib/features/sites/Gate.svelte';
  import SitePackages from '#lib/features/sites/packages/SitePackages.svelte';
</script>

<Gate needs="getComposer"><SitePackages /></Gate>
