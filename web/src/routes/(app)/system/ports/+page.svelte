<script lang="ts">
  import PortList from '#lib/features/system/PortList.svelte';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if allowed('listPorts')}<PortList />{:else}<Forbidden />{/if}
