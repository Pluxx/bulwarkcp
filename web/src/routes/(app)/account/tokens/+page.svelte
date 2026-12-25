<script lang="ts">
  import TokenList from '#lib/features/account/TokenList.svelte';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if allowed('listTokens')}<TokenList />{:else}<Forbidden />{/if}
