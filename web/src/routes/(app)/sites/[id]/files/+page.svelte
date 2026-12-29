<script lang="ts">
  import { page } from '$app/state';
  import Gate from '#lib/features/sites/Gate.svelte';
  import FileBrowser from '#lib/features/sites/files/FileBrowser.svelte';
  import { siteFiles } from '#lib/features/sites/files/source.ts';
</script>

<Gate needs="listFiles"><FileBrowser source={siteFiles(Number(page.params.id))} /></Gate>
