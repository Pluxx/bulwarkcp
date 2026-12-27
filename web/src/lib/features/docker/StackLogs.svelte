<script lang="ts">
  import { api, ok } from '#lib/api/client.ts';
  import { keys } from '#lib/keys.ts';
  import LogSearch from './LogSearch.svelte';
  import type { Stack } from './stack.ts';

  let { stack }: { stack: Stack } = $props();
</script>

<LogSearch name={stack.name} queryKey={keys.stacks.logs(stack.id)} load={(lines, q, signal) => ok(api.GET('/stacks/{id}/logs', { params: { path: { id: stack.id }, query: { lines, ...(q && { q }) } }, signal }))} />
