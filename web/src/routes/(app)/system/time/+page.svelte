<script lang="ts">
  import ServerTime from '#lib/features/system/ServerTime.svelte';
  import SwapFile from '#lib/features/system/SwapFile.svelte';
  import { allowed } from '#lib/session.svelte.ts';
  import Forbidden from '#lib/ui/Forbidden.svelte';
</script>

{#if allowed('setTime')}<div class="grid max-w-3xl gap-4"><ServerTime /><SwapFile /></div>{:else}<Forbidden />{/if}
