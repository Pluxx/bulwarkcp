<script lang="ts">
  import DriveList from '#lib/features/drives/DriveList.svelte';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if allowed('listDrives')}<DriveList />{:else}<Forbidden />{/if}
