<script lang="ts">
  import ChannelList from '#lib/features/monitoring/ChannelList.svelte';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if allowed('listChannels')}<div class="max-w-4xl"><ChannelList /></div>{:else}<Forbidden />{/if}
