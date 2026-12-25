<script lang="ts">
  import { page } from '$app/state';
  import Gate from '#lib/features/sites/Gate.svelte';
  import SiteFiles from '#lib/features/sites/files/SiteFiles.svelte';
</script>

<Gate needs="listFiles"><SiteFiles id={Number(page.params.id)} /></Gate>
