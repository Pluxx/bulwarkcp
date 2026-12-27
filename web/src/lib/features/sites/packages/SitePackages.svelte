<script lang="ts">
  import { openSite } from '../site.ts';
  import ComposerPackages from './ComposerPackages.svelte';
  import WordPressExtensions from './WordPressExtensions.svelte';

  const open = openSite();
  const site = $derived(open());
  const wordpress = $derived(site.app === 'wordpress');
</script>

{#if wordpress}<WordPressExtensions siteId={site.id} />{/if}
<ComposerPackages siteId={site.id} quiet={wordpress} />
