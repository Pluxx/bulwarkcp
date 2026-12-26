<script lang="ts">
  import SshSettings from '#lib/features/ssh/SshSettings.svelte';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if allowed('getSsh')}<SshSettings />{:else}<Forbidden />{/if}
