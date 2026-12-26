<script lang="ts">
  import SystemLog from '#lib/features/system/SystemLog.svelte';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if allowed('readSystemLog')}<SystemLog />{:else}<Forbidden />{/if}
