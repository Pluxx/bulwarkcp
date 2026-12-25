<script lang="ts">
  import Gate from '#lib/features/sites/Gate.svelte';
  import { mainDomain, openSite } from '#lib/features/sites/site.ts';
  import SiteTerminal from '#lib/features/sites/terminal/SiteTerminal.svelte';

  const open = openSite();
  const site = $derived({ id: open().id, state: open().state, domain: mainDomain(open()) });
</script>

<Gate needs="openTerminal"><SiteTerminal {site} /></Gate>
