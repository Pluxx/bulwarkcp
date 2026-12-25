<script lang="ts">
  import CodeStep from '#lib/features/auth/CodeStep.svelte';
  import PasswordStep from '#lib/features/auth/PasswordStep.svelte';
  import { session } from '#lib/session.svelte.ts';
</script>

{#if session.info?.state === 'second_factor'}<CodeStep />{:else}<PasswordStep />{/if}
