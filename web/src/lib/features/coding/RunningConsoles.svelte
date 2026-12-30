<script lang="ts">
  import { onMount } from 'svelte';
  import { createQuery } from '@tanstack/svelte-query';
  import { api, ok } from '#lib/api/client.ts';
  import { messages } from '#lib/i18n/index.ts';
  import ConsoleBox from './ConsoleBox.svelte';
  import type { Tool, Workspace } from './queries.ts';

  const t = messages('coding.running', { title: 'Running now' });
  let { workspaces, tools }: { workspaces: Workspace[]; tools: Tool[] } = $props();
  const running = $derived(workspaces.flatMap((workspace) => workspace.consoles.filter(({ awake }) => awake).map((console) => ({ workspace, console }))).toSorted((a, b) => Number(b.console.state === 'waiting') - Number(a.console.state === 'waiting')));
  const screens = createQuery(() => ({
    queryKey: ['console-screens'], queryFn: () => ok(api.GET('/coding/screens')), enabled: running.length > 0,
    // A console draws its picture each minute, the first one after a few seconds.
    refetchInterval: ({ state }) => (running.every(({ console }) => state.data?.some(({ id }) => id === console.id)) ? 15_000 : 10_000),
  }));
  let now = $state(Date.now() / 1000);
  onMount(() => {
    const timer = setInterval(() => !document.hidden && (now = Date.now() / 1000), 1000);
    return () => clearInterval(timer);
  });
</script>

{#if running.length}
  <section class="grid gap-3" aria-labelledby="coding-running">
    <h2 id="coding-running" class="text-[15px] font-semibold">{t('title')}</h2>
    <ul class="grid gap-4 md:grid-cols-2">
      {#each running as { workspace, console } (console.id)}<ConsoleBox {console} {workspace} {tools} {now} text={screens.data?.find(({ id }) => id === console.id)?.text} />{/each}
    </ul>
  </section>
{/if}
